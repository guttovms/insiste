package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/guttovms/insiste/internal/awsconn"
	"github.com/guttovms/insiste/internal/delivery"
	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/intake"
	"github.com/guttovms/insiste/internal/local"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/guttovms/insiste/internal/queue"
	"github.com/guttovms/insiste/internal/shop"
	"github.com/guttovms/insiste/internal/tracing/export"
	"github.com/guttovms/insiste/internal/tracing/tracingtest"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace/noop"
)

const secret = "whsec_test"

var clients awsconn.Clients

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		return
	}
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	start := func(image, port string) (string, testcontainers.Container) {
		c, err := testcontainers.Run(ctx, image, testcontainers.WithExposedPorts(port),
			testcontainers.WithWaitStrategy(wait.ForListeningPort(port)))
		if err != nil {
			panic(err)
		}
		url, err := c.PortEndpoint(ctx, port, "http")
		if err != nil {
			panic(err)
		}
		return url, c
	}
	sqsURL, elasticMQ := start("softwaremill/elasticmq-native:1.7.1", "9324/tcp")
	defer elasticMQ.Terminate(ctx)
	dynamoURL, dynamo := start("amazon/dynamodb-local:3.3.2", "8000/tcp")
	defer dynamo.Terminate(ctx)
	clients = awsconn.Local(sqsURL, dynamoURL)
	return m.Run()
}

type system struct {
	table   string
	url     string
	intake  *intake.Handler
	handler *delivery.Handler
	history *history.Store
	queue   *queue.Queue
	shop    *shop.Shop
	logs    *safeBuffer
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newSystem(t *testing.T) *system {
	t.Helper()
	name := rand.Text()
	url, err := local.Setup(t.Context(), clients, name, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	providers := map[provider.Name]provider.Provider{
		provider.Stripe:  provider.NewStripe(secret),
		provider.Shopify: provider.NewShopify(secret),
	}
	s := &system{
		table:   name,
		url:     url,
		history: history.New(clients.Dynamo, name, time.Now),
		queue:   queue.New(clients.SQS, url),
		logs:    &safeBuffer{},
	}
	log := slog.New(slog.NewJSONHandler(s.logs, nil))
	s.shop = &shop.Shop{Providers: providers, Controls: true, Log: log}
	server := httptest.NewServer(s.shop)
	t.Cleanup(server.Close)
	targets := map[provider.Name]delivery.Target{}
	for name, p := range providers {
		targets[name] = delivery.Target{Provider: p, URL: server.URL + "/" + string(name)}
	}
	s.intake = &intake.Handler{Providers: providers, Queue: s.queue, Now: time.Now, Log: log}
	s.handler = &delivery.Handler{
		Targets: targets, History: s.history, Queue: s.queue, Client: delivery.NewClient(),
		Policy: delivery.Policy{Waits: []time.Duration{time.Second}, Deadline: time.Minute},
		Now:    time.Now, Random: func() float64 { return 0.5 }, Log: log,
	}
	return s
}

func (s *system) work(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	var group sync.WaitGroup
	group.Go(func() { local.Work(ctx, s.queue, s.handler, s.handler.Log) })
	t.Cleanup(func() { stop(); group.Wait() })
}

func (s *system) send(t *testing.T, name provider.Name, id string) {
	t.Helper()
	h, body := fake.Notice(name, secret, id, time.Now())
	r := httptest.NewRequest(http.MethodPost, "/"+string(name), bytes.NewReader(body))
	r.Header = h
	w := httptest.NewRecorder()
	s.intake.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("intake answered %d", w.Code)
	}
}

func (s *system) turn(path string) {
	s.shop.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, nil))
}

func (s *system) waitFor(t *testing.T, key string, state history.State, attempts int) *history.Record {
	t.Helper()
	var rec *history.Record
	for range 150 {
		var err error
		if rec, err = s.history.Get(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		if rec != nil && rec.State == state && rec.Attempts >= attempts && s.written(t, *rec) {
			return rec
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s never became %s with %d attempts, last seen: %+v", key, state, attempts, rec)
	return nil
}

func (s *system) written(t *testing.T, rec history.Record) bool {
	t.Helper()
	attempts, err := s.history.Attempts(t.Context(), rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) == 0 {
		return false
	}
	last := attempts[len(attempts)-1]
	return last.Round == rec.Round && last.Number == rec.Attempts
}

func TestANoticeSurvivesAnOutage(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.turn("/off")
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.send(t, provider.Shopify, "delivery-1")
	s.waitFor(t, "stripe/evt_1", history.Pending, 2)
	s.waitFor(t, "shopify/delivery-1", history.Pending, 2)
	if open, err := s.history.Open(t.Context()); err != nil || len(open) != 2 {
		t.Fatalf("got %d open, %v", len(open), err)
	}

	s.turn("/on")
	rec := s.waitFor(t, "stripe/evt_1", history.Delivered, 3)
	s.waitFor(t, "shopify/delivery-1", history.Delivered, 3)
	if got := s.shop.Accepted(); got["stripe/evt_1"] != 1 || got["shopify/delivery-1"] != 1 {
		t.Fatalf("got %v", got)
	}
	if open, err := s.history.Open(t.Context()); err != nil || len(open) != 0 {
		t.Fatalf("got %d open, %v", len(open), err)
	}
	attempts, err := s.history.Attempts(t.Context(), "stripe/evt_1")
	if err != nil || len(attempts) != rec.Attempts {
		t.Fatalf("got %d attempts, want %d: %v", len(attempts), rec.Attempts, err)
	}
	for i, a := range attempts {
		if a.Number != i+1 {
			t.Fatalf("attempts out of order: %+v", attempts)
		}
	}
}

type crashOnSave struct {
	delivery.History
	once sync.Once
}

func (c *crashOnSave) Save(ctx context.Context, seen, next history.Record, a history.Attempt) error {
	var err error
	c.once.Do(func() { err = errors.New("stopped before saving") })
	if err != nil {
		return err
	}
	return c.History.Save(ctx, seen, next, a)
}

func TestStoppingBeforeSavingRepeatsTheDelivery(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.handler.History = &crashOnSave{History: s.history}
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.waitFor(t, "stripe/evt_1", history.Delivered, 1)
	if got := s.shop.Accepted()["stripe/evt_1"]; got != 2 {
		t.Fatalf("got %d deliveries, want 2: repeating is better than losing", got)
	}
}

type crashOnDelay struct {
	delivery.Delayer
	once sync.Once
}

func (c *crashOnDelay) Delay(ctx context.Context, receipt string, wait time.Duration) error {
	var err error
	c.once.Do(func() { err = errors.New("stopped before the delay") })
	if err != nil {
		return err
	}
	return c.Delayer.Delay(ctx, receipt, wait)
}

func TestStoppingBeforeTheDelayDoesNotLoseTheMessage(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.handler.Queue = &crashOnDelay{Delayer: s.queue}
	s.turn("/off")
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.waitFor(t, "stripe/evt_1", history.Pending, 1)
	s.turn("/on")
	s.waitFor(t, "stripe/evt_1", history.Delivered, 2)
}

func TestOnlyOneRoundFollowsWhenTheSameNoticeArrivesTwice(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.turn("/off")
	s.handler.Queue = noDelay{}
	for i := range 100 {
		packed, err := event.Compress([]byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		e := event.Event{Provider: provider.Stripe, ID: fmt.Sprintf("evt_%d", i), Body: packed, Headers: http.Header{}}
		var results [2]bool
		var group sync.WaitGroup
		for n := range results {
			group.Go(func() {
				done, err := s.handler.Handle(t.Context(), e.NewRound(time.Now()), "")
				if err != nil {
					t.Error(err)
				}
				results[n] = done
			})
		}
		group.Wait()
		if results[0] == results[1] {
			t.Fatalf("event %d: got %v, want one dropped and one waiting", i, results)
		}
		if rec, err := s.history.Get(t.Context(), e.Key()); err != nil || rec.Attempts != 1 {
			t.Fatalf("event %d: got %+v, %v", i, rec, err)
		}
	}
}

type noDelay struct{}

func (noDelay) Delay(context.Context, string, time.Duration) error { return nil }

func TestLogsNeverShowTheNotice(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.turn("/off")
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.send(t, provider.Shopify, "delivery-1")
	h, body := fake.Notice(provider.Shopify, "wrong secret", "delivery-2", time.Now())
	r := httptest.NewRequest(http.MethodPost, "/shopify", bytes.NewReader(body))
	r.Header = h
	s.intake.ServeHTTP(httptest.NewRecorder(), r)
	s.waitFor(t, "stripe/evt_1", history.Pending, 1)
	s.turn("/on")
	s.waitFor(t, "stripe/evt_1", history.Delivered, 2)

	logs := s.logs.String()
	if !strings.Contains(logs, "stripe/evt_1") || !strings.Contains(logs, "invalid signature") {
		t.Fatalf("the logs should name the event and the refusal: %s", logs)
	}
	for _, private := range []string{fake.Customer, secret, "v1=", h.Get("X-Shopify-Hmac-Sha256"), provider.SignShopify(secret, body)} {
		if strings.Contains(logs, private) {
			t.Fatalf("the logs show %q", private)
		}
	}
}

func TestEverythingExpires30DaysAfterArrival(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	rec := s.waitFor(t, "stripe/evt_1", history.Delivered, 1)

	out, err := clients.Dynamo.Scan(t.Context(), &dynamodb.ScanInput{TableName: &s.table})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 3 {
		t.Fatalf("got %d items, want the state, the content and one attempt", len(out.Items))
	}
	want := strconv.FormatInt(rec.ReceivedAt.AddDate(0, 0, 30).Unix(), 10)
	for _, item := range out.Items {
		if got, ok := item["expires_at"].(*types.AttributeValueMemberN); !ok || got.Value != want {
			t.Fatalf("got %v, want %s in %v", item["expires_at"], want, item["sk"])
		}
	}
}

func TestARoundAfterTheExpiryKeepsTheArrivalDate(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	arrived := time.Now().AddDate(0, 0, -29)
	e := event.Event{Provider: provider.Stripe, ID: "evt_1", Body: []byte("x"), ReceivedAt: arrived}
	if _, err := s.history.Create(t.Context(), e.NewRound(arrived)); err != nil {
		t.Fatal(err)
	}
	stored, err := s.history.Content(t.Context(), "stripe/evt_1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clients.Dynamo.DeleteItem(t.Context(), &dynamodb.DeleteItemInput{
		TableName: &s.table,
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: "stripe/evt_1"},
			"sk": &types.AttributeValueMemberS{Value: "STATE"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	rec, err := s.history.Create(t.Context(), stored.NewRound(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if want := arrived.AddDate(0, 0, 30).Unix(); rec.ExpiresAt != want || rec.ReceivedAt.Unix() != arrived.Unix() {
		t.Fatalf("got %+v, want it to expire at %d", rec, want)
	}
}

func TestABadMessageDoesNotHoldTheOthers(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	if _, err := clients.SQS.SendMessage(t.Context(), &sqs.SendMessageInput{
		QueueUrl: &s.url, MessageBody: aws.String(`{"id": "Maria Exemplo`),
	}); err != nil {
		t.Fatal(err)
	}
	s.send(t, provider.Stripe, "evt_1")
	batch, err := s.queue.Receive(t.Context(), time.Second)
	if len(batch) != 1 || batch[0].Message.Key() != "stripe/evt_1" {
		t.Fatalf("got %d messages", len(batch))
	}
	if err == nil || strings.Contains(err.Error(), "Maria") {
		t.Fatalf("got %v, want an error without the content", err)
	}
}

func (s *system) lateEvent(t *testing.T, id string) (older, newer event.Message) {
	t.Helper()
	h, body := fake.Notice(provider.Stripe, secret, id, time.Now())
	packed, err := event.Compress(body)
	if err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-20 * time.Minute)
	e := event.Event{Provider: provider.Stripe, ID: id, Body: packed, Headers: h, ReceivedAt: then}
	older, newer = e.NewRound(then), e.NewRound(time.Now())
	past := history.New(clients.Dynamo, s.table, func() time.Time { return then })
	if _, err := past.Create(t.Context(), older); err != nil {
		t.Fatal(err)
	}
	return older, newer
}

func TestAnOlderRoundDoesNotRepeatTheDelivery(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.handler.Queue = noDelay{}
	older, newer := s.lateEvent(t, "evt_1")
	for _, m := range []event.Message{newer, older} {
		if done, err := s.handler.Handle(t.Context(), m, ""); !done || err != nil {
			t.Fatalf("got %v, %v", done, err)
		}
	}
	if got := s.shop.Accepted()["stripe/evt_1"]; got != 1 {
		t.Fatalf("got %d deliveries, want 1", got)
	}
}

func TestALateNoticeIsTakenByOneRoundOnly(t *testing.T) {
	t.Parallel()
	s := newSystem(t)
	s.turn("/off")
	s.handler.Queue = noDelay{}
	s.handler.Policy.Deadline = time.Hour
	for i := range 100 {
		older, newer := s.lateEvent(t, fmt.Sprintf("evt_%d", i))
		var group sync.WaitGroup
		for _, m := range []event.Message{older, newer} {
			group.Go(func() {
				if _, err := s.handler.Handle(t.Context(), m, ""); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		if attempts, err := s.history.Attempts(t.Context(), older.Key()); err != nil || len(attempts) != 1 {
			t.Fatalf("event %d: got %d attempts, want 1: %v", i, len(attempts), err)
		}
	}
}

func TestOneNoticeCanBeFollowedFromArrivalToDelivery(t *testing.T) {
	recorder := tracingtest.Record(t)
	s := newSystem(t)
	s.turn("/off")
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.waitFor(t, "stripe/evt_1", history.Pending, 2)
	s.turn("/on")
	rec := s.waitFor(t, "stripe/evt_1", history.Delivered, 3)
	for range 50 {
		if len(tracingtest.Named(recorder, "deliver")) == rec.Attempts {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	sent := tracingtest.Named(recorder, "send")
	attempts := tracingtest.Named(recorder, "deliver")
	if len(sent) != 1 || len(attempts) != rec.Attempts {
		t.Fatalf("got %d arrivals and %d attempts, want 1 and %d", len(sent), len(attempts), rec.Attempts)
	}
	for _, span := range attempts {
		if links := span.Links(); len(links) != 1 || links[0].SpanContext.SpanID() != sent[0].SpanContext().SpanID() {
			t.Fatalf("got links %+v", links)
		}
	}

	out, err := clients.Dynamo.Scan(t.Context(), &dynamodb.ScanInput{TableName: &s.table})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(out.Items)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stored), "stripe/evt_1") || strings.Contains(string(stored), sent[0].SpanContext().TraceID().String()) {
		t.Fatalf("the history kept the trace: %s", stored)
	}
}

func TestANoticeArrivesWhenTheTracingServerIsDown(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	s := newSystem(t)
	stop, err := export.Start(t.Context(), "insiste", s.handler.Log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	s.work(t)
	s.send(t, provider.Stripe, "evt_1")
	s.waitFor(t, "stripe/evt_1", history.Delivered, 1)
	stop()
	if logs := s.logs.String(); !strings.Contains(logs, `"level":"WARN","msg":"tracing"`) || strings.Contains(logs, `"level":"ERROR"`) {
		t.Fatalf("got %s", logs)
	}
}
