package intake

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/fake"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/guttovms/insiste/internal/tracing"
	"github.com/guttovms/insiste/internal/tracing/tracingtest"
)

type memoryQueue struct {
	sent []event.Message
	err  error
}

func (q *memoryQueue) Send(_ context.Context, m event.Message) error {
	if q.err == nil {
		q.sent = append(q.sent, m)
	}
	return q.err
}

func post(q *memoryQueue, path string, h http.Header, body []byte) int {
	handler := &Handler{
		Providers: map[provider.Name]provider.Provider{
			provider.Stripe:  provider.NewStripe("s1"),
			provider.Shopify: provider.NewShopify("s2"),
		},
		Queue: q, Now: time.Now, Log: slog.New(slog.DiscardHandler),
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	r.Header = h
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w.Code
}

func TestAcceptsASignedNotice(t *testing.T) {
	for name, secret := range map[provider.Name]string{provider.Stripe: "s1", provider.Shopify: "s2"} {
		q := &memoryQueue{}
		h, body := fake.Notice(name, secret, "id_1", time.Now())
		if code := post(q, "/"+string(name), h, body); code != http.StatusOK {
			t.Fatalf("%s: got %d", name, code)
		}
		if len(q.sent) != 1 || q.sent[0].Key() != string(name)+"/id_1" {
			t.Fatalf("%s: got %+v", name, q.sent)
		}
		if q.sent[0].ReceivedAt.IsZero() {
			t.Fatalf("%s: the arrival date is missing", name)
		}
		if raw, err := q.sent[0].RawBody(); err != nil || !bytes.Equal(raw, body) {
			t.Fatalf("%s: body changed: %q, %v", name, raw, err)
		}
	}
}

func TestRefusesWithoutTouchingTheQueue(t *testing.T) {
	signed := func(body []byte) http.Header {
		h := http.Header{}
		provider.NewStripe("s1").Sign(h, body, time.Now())
		return h
	}
	noise := make([]byte, event.MaxCompressed)
	rand.Read(noise)
	incompressible := []byte(`{"id":"evt_1","noise":"` + hex.EncodeToString(noise) + `"}`)
	noID := []byte(`{"object":"event"}`)
	good := []byte(`{"id":"evt_1"}`)

	cases := []struct {
		name string
		path string
		h    http.Header
		body []byte
		want int
	}{
		{"unknown path", "/paypal", signed(good), good, http.StatusNotFound},
		{"no signature", "/stripe", http.Header{}, good, http.StatusUnauthorized},
		{"changed body", "/stripe", signed(good), []byte(`{"id":"evt_2"}`), http.StatusUnauthorized},
		{"no event id", "/stripe", signed(noID), noID, http.StatusBadRequest},
		{"too large for the database", "/stripe", signed(incompressible), incompressible, http.StatusRequestEntityTooLarge},
		{"too large to read", "/stripe", http.Header{}, make([]byte, maxBody+1), http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := &memoryQueue{}
			if got := post(q, c.path, c.h, c.body); got != c.want {
				t.Fatalf("got %d, want %d", got, c.want)
			}
			if len(q.sent) != 0 {
				t.Fatal("a refused notice reached the queue")
			}
		})
	}
}

func TestAsksForANewAttemptWhenTheQueueFails(t *testing.T) {
	h, body := fake.Notice(provider.Stripe, "s1", "evt_1", time.Now())
	if code := post(&memoryQueue{err: errors.New("queue is down")}, "/stripe", h, body); code != http.StatusInternalServerError {
		t.Fatalf("got %d, want 500", code)
	}
}

func TestTheMessageCarriesTheTraceOfTheArrival(t *testing.T) {
	recorder := tracingtest.Record(t)
	q := &memoryQueue{}
	h, body := fake.Notice(provider.Stripe, "s1", "evt_1", time.Now())
	h.Set("Traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	post(q, "/stripe", h, body)

	received, sent := tracingtest.Named(recorder, "receive")[0], tracingtest.Named(recorder, "send")[0]
	if received.Parent().IsValid() || received.SpanContext().TraceID().String() == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatal("a public address must not choose the trace")
	}
	if sent.Parent().SpanID() != received.SpanContext().SpanID() {
		t.Fatal("the sending is outside the arrival")
	}
	if got := tracing.Link(q.sent[0].Trace).SpanContext.SpanID(); got != sent.SpanContext().SpanID() {
		t.Fatalf("the message carries %v, want %v", got, sent.SpanContext().SpanID())
	}
	if got := tracingtest.Value(received, "insiste.event"); got != "stripe/evt_1" {
		t.Fatalf("got %v", got)
	}
	if got := tracingtest.Value(received, "http.response.status_code"); got != int64(http.StatusOK) {
		t.Fatalf("got %v", got)
	}
}

func TestAForgedNoticeDoesNotNameTheEvent(t *testing.T) {
	recorder := tracingtest.Record(t)
	h, body := fake.Notice(provider.Stripe, "another secret", "evt_1", time.Now())
	post(&memoryQueue{}, "/stripe", h, body)
	received := tracingtest.Named(recorder, "receive")[0]
	if got := tracingtest.Value(received, "insiste.event"); got != nil {
		t.Fatalf("got %v", got)
	}
	if got := tracingtest.Value(received, "http.response.status_code"); got != int64(http.StatusUnauthorized) {
		t.Fatalf("got %v", got)
	}
}
