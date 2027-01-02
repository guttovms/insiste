package delivery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/history"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/guttovms/insiste/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type History interface {
	Get(ctx context.Context, key string) (*history.Record, error)
	Create(ctx context.Context, m event.Message) (history.Record, error)
	Reopen(ctx context.Context, seen history.Record, m event.Message) (history.Record, error)
	Resume(ctx context.Context, seen history.Record) (history.Record, error)
	Save(ctx context.Context, seen, next history.Record, a history.Attempt) error
}

type Delayer interface {
	Delay(ctx context.Context, receipt string, wait time.Duration) error
}

type Target struct {
	Provider provider.Provider
	URL      string
}

type Handler struct {
	Targets map[provider.Name]Target
	History History
	Queue   Delayer
	Client  *http.Client
	Policy  Policy
	Now     func() time.Time
	Random  func() float64
	Log     *slog.Logger
}

func NewClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Handle reports whether the message can leave the queue.
func (h *Handler) Handle(ctx context.Context, m event.Message, receipt string) (bool, error) {
	ctx, span := tracing.Start(ctx, "deliver", trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithLinks(tracing.Link(m.Trace)),
		trace.WithAttributes(attribute.String("insiste.provider", string(m.Provider)), attribute.String("insiste.event", m.Key())))
	defer span.End()
	done, err := h.handle(ctx, m, receipt)
	if err != nil {
		span.SetStatus(codes.Error, "internal")
	}
	return done, err
}

func (h *Handler) handle(ctx context.Context, m event.Message, receipt string) (bool, error) {
	span := trace.SpanFromContext(ctx)
	target, ok := h.Targets[m.Provider]
	if !ok {
		return false, fmt.Errorf("no target for provider %q", m.Provider)
	}
	rec, err := h.claim(ctx, m)
	if err != nil {
		return false, err
	}
	if rec == nil {
		h.Log.InfoContext(ctx, "dropped", "event", m.Key())
		span.SetAttributes(attribute.String("insiste.state", "dropped"))
		return true, nil
	}

	a := history.Attempt{Round: m.Round, Number: rec.Attempts + 1, At: h.Now()}
	if a.Status, a.Failure, err = h.tracedPost(ctx, m, target); err != nil {
		return false, err
	}
	a.Took = h.Now().Sub(a.At)

	next := *rec
	next.State, next.Attempts = history.Delivered, a.Number
	var wait time.Duration
	if a.Failure != "" {
		var again bool
		if wait, again = h.Policy.Next(a.Number, m.StartedAt, h.Now(), h.Random()); again {
			next.State, next.NextAt = history.Pending, h.Now().UTC().Add(wait)
		} else {
			next.State = history.GaveUp
		}
	}
	age := int(h.Now().Sub(m.StartedAt).Seconds())
	h.Log.InfoContext(ctx, "attempt", "event", m.Key(), "number", a.Number, "state", next.State, "status", a.Status, "failure", a.Failure,
		"age_seconds", age)
	span.SetAttributes(attribute.Int("insiste.attempt", a.Number), attribute.String("insiste.state", string(next.State)),
		attribute.Int("insiste.age_seconds", age), attribute.Int("insiste.wait_seconds", int(wait.Seconds())))
	if a.Failure != "" {
		span.SetAttributes(attribute.String("insiste.failure", a.Failure))
		span.SetStatus(codes.Error, a.Failure)
	}

	if err := h.save(ctx, *rec, next, a); err != nil {
		return false, err
	}
	if next.State != history.Pending {
		return true, nil
	}
	return false, h.Queue.Delay(ctx, receipt, wait)
}

func (h *Handler) save(ctx context.Context, seen, next history.Record, a history.Attempt) error {
	ctx, span := tracing.Start(ctx, "save")
	defer span.End()
	return h.History.Save(ctx, seen, next, a)
}

func (h *Handler) claim(ctx context.Context, m event.Message) (*history.Record, error) {
	ctx, span := tracing.Start(ctx, "claim")
	defer span.End()
	for range 3 {
		seen, err := h.History.Get(ctx, m.Key())
		if err != nil {
			return nil, err
		}
		var rec history.Record
		switch Decide(seen, m, h.Now()) {
		case Drop:
			return nil, nil
		case Deliver:
			if !seen.Abandoned(h.Now()) {
				return seen, nil
			}
			rec, err = h.History.Resume(ctx, *seen)
		case Create:
			rec, err = h.History.Create(ctx, m)
		case Reopen:
			rec, err = h.History.Reopen(ctx, *seen, m)
		}
		if err == nil {
			return &rec, nil
		}
		if !errors.Is(err, history.ErrChanged) {
			return nil, err
		}
	}
	return nil, history.ErrChanged
}

func (h *Handler) tracedPost(ctx context.Context, m event.Message, target Target) (int, string, error) {
	ctx, span := tracing.Start(ctx, "post", trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	status, failure, err := h.post(ctx, m, target)
	if status != 0 {
		span.SetAttributes(attribute.Int("http.response.status_code", status))
	}
	if failure != "" {
		span.SetStatus(codes.Error, failure)
	}
	return status, failure, err
}

func (h *Handler) post(ctx context.Context, m event.Message, target Target) (int, string, error) {
	body, err := m.RawBody()
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header = m.Headers.Clone()
	target.Provider.Sign(req.Header, body, h.Now())

	res, err := h.Client.Do(req)
	if err != nil {
		var network net.Error
		if errors.As(err, &network) && network.Timeout() {
			return 0, "timeout", nil
		}
		return 0, "connection", nil
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, "refused", nil
	}
	return res.StatusCode, "", nil
}
