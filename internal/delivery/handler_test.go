package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/stripe/stripe-go/v87/webhook"
)

const secret = "whsec_test"

type memoryHistory struct {
	rec      *history.Record
	attempts []history.Attempt
}

func (m *memoryHistory) Get(context.Context, string) (*history.Record, error) { return m.rec, nil }

func (m *memoryHistory) Create(_ context.Context, msg event.Message) (history.Record, error) {
	m.rec = &history.Record{Key: msg.Key(), State: history.Pending, Round: msg.Round}
	return *m.rec, nil
}

func (m *memoryHistory) Reopen(_ context.Context, seen history.Record, msg event.Message) (history.Record, error) {
	m.rec = &history.Record{Key: seen.Key, State: history.Pending, Round: msg.Round}
	return *m.rec, nil
}

func (m *memoryHistory) Resume(_ context.Context, seen history.Record) (history.Record, error) {
	return seen, nil
}

func (m *memoryHistory) Save(_ context.Context, _, next history.Record, a history.Attempt) error {
	m.rec = &next
	m.attempts = append(m.attempts, a)
	return nil
}

type memoryDelay struct{ waits []time.Duration }

func (d *memoryDelay) Delay(_ context.Context, _ string, wait time.Duration) error {
	d.waits = append(d.waits, wait)
	return nil
}

type bench struct {
	*Handler
	history *memoryHistory
	delay   *memoryDelay
	now     time.Time
	msg     event.Message
	body    []byte
}

func newBench(t *testing.T, shop http.HandlerFunc) *bench {
	server := httptest.NewServer(shop)
	t.Cleanup(server.Close)
	b := &bench{history: &memoryHistory{}, delay: &memoryDelay{}, now: time.Now()}
	p := provider.NewStripe(secret)
	h, body := fake.Notice(provider.Stripe, secret, "evt_1", b.now)
	packed, err := event.Compress(body)
	if err != nil {
		t.Fatal(err)
	}
	b.body = body
	b.msg = event.Event{Provider: provider.Stripe, ID: "evt_1", Body: packed, Headers: p.Forward(h)}.NewRound(b.now)
	b.Handler = &Handler{
		Targets: map[provider.Name]Target{provider.Stripe: {Provider: p, URL: server.URL}},
		History: b.history, Queue: b.delay, Client: NewClient(), Policy: production,
		Now: func() time.Time { return b.now }, Random: func() float64 { return 0.5 },
		Log: slog.New(slog.DiscardHandler),
	}
	return b
}

func (b *bench) handle(t *testing.T) bool {
	t.Helper()
	done, err := b.Handle(t.Context(), b.msg, "receipt")
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func TestDeliversTheSameBytesWithAFreshSignature(t *testing.T) {
	var got []byte
	var signature string
	b := newBench(t, func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		signature = r.Header.Get("Stripe-Signature")
	})
	if !b.handle(t) {
		t.Fatal("a delivered message should leave the queue")
	}
	if string(got) != string(b.body) {
		t.Fatalf("got %q, want %q", got, b.body)
	}
	if err := webhook.ValidatePayload(got, signature, secret); err != nil {
		t.Fatalf("the official library refused the delivery: %v", err)
	}
	if b.history.rec.State != history.Delivered || len(b.delay.waits) != 0 {
		t.Fatalf("got %+v, waits %v", b.history.rec, b.delay.waits)
	}
}

func TestAnythingOutside200To299IsAFailure(t *testing.T) {
	for _, status := range []int{301, 400, 404, 500, 503} {
		b := newBench(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
		})
		if b.handle(t) {
			t.Fatalf("%d: a refused message should stay in the queue", status)
		}
		a := b.history.attempts[0]
		if b.history.rec.State != history.Pending || a.Status != status || a.Failure != "refused" {
			t.Fatalf("%d: got %+v, %+v", status, b.history.rec, a)
		}
		if len(b.delay.waits) != 1 || b.delay.waits[0] != time.Minute || !b.history.rec.NextAt.Equal(b.now.Add(time.Minute)) {
			t.Fatalf("%d: got waits %v, next at %v", status, b.delay.waits, b.history.rec.NextAt)
		}
	}
}

func TestNamesNetworkFailures(t *testing.T) {
	b := newBench(t, func(http.ResponseWriter, *http.Request) { time.Sleep(200 * time.Millisecond) })
	b.Client.Timeout = 20 * time.Millisecond
	b.handle(t)
	b.Targets[provider.Stripe] = Target{Provider: provider.NewStripe(secret), URL: "http://127.0.0.1:1"}
	b.handle(t)
	if first, second := b.history.attempts[0].Failure, b.history.attempts[1].Failure; first != "timeout" || second != "connection" {
		t.Fatalf("got %q and %q", first, second)
	}
}

func TestGivesUpAfterTheDeadlineAndStartsAgainOnANewRound(t *testing.T) {
	open := false
	b := newBench(t, func(w http.ResponseWriter, _ *http.Request) {
		if !open {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	b.handle(t)
	b.now = b.now.Add(72 * time.Hour)
	if !b.handle(t) || b.history.rec.State != history.GaveUp {
		t.Fatalf("got %+v", b.history.rec)
	}
	if !b.handle(t) || len(b.history.attempts) != 2 {
		t.Fatal("the same round should be dropped after giving up")
	}

	open = true
	b.msg = b.msg.NewRound(b.now)
	if !b.handle(t) || b.history.rec.State != history.Delivered || b.history.rec.Attempts != 1 {
		t.Fatalf("got %+v", b.history.rec)
	}
}

func TestKeepsAMessageWithoutATarget(t *testing.T) {
	b := newBench(t, func(http.ResponseWriter, *http.Request) {})
	b.Targets = nil
	if done, err := b.Handle(t.Context(), b.msg, "receipt"); done || err == nil {
		t.Fatalf("got %v, %v", done, err)
	}
}

func TestTheLogShowsHowLongTheRoundHasWaited(t *testing.T) {
	b := newBench(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	var logs bytes.Buffer
	b.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	b.now = b.now.Add(90 * time.Minute)
	b.handle(t)
	var line struct {
		Msg   string `json:"msg"`
		State string `json:"state"`
		Age   int    `json:"age_seconds"`
	}
	if err := json.Unmarshal(logs.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	if line.Msg != "attempt" || line.State != "pending" || line.Age != 5400 {
		t.Fatalf("got %+v", line)
	}
}
