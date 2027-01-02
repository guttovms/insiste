package intake

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/guttovms/insiste/internal/event"
	"github.com/guttovms/insiste/internal/provider"
	"github.com/guttovms/insiste/internal/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const maxBody = 6 << 20

type Sender interface {
	Send(ctx context.Context, m event.Message) error
}

type Handler struct {
	Providers map[provider.Name]provider.Provider
	Queue     Sender
	Now       func() time.Time
	Log       *slog.Logger
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := provider.Name(strings.TrimPrefix(r.URL.Path, "/"))
	p, known := h.Providers[name]
	if !known {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx, span := tracing.Start(r.Context(), "receive", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	r = r.WithContext(ctx)
	id, status, err := h.accept(w, r, name, p)
	span.SetAttributes(attribute.String("insiste.provider", string(name)), attribute.Int("http.response.status_code", status))
	if id != "" {
		span.SetAttributes(attribute.String("insiste.event", string(name)+"/"+id))
	}
	if status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, "queue")
	}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
	}
	h.Log.Log(r.Context(), level, "intake", "provider", name, "event", id, "status", status, "error", err)
	w.WriteHeader(status)
}

func (h *Handler) accept(w http.ResponseWriter, r *http.Request, name provider.Name, p provider.Provider) (string, int, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return "", http.StatusRequestEntityTooLarge, event.ErrTooLarge
		}
		return "", http.StatusBadRequest, err
	}
	if err := p.Verify(r.Header, body, h.Now()); err != nil {
		return "", http.StatusUnauthorized, err
	}
	id, err := p.EventID(r.Header, body)
	if err != nil {
		return "", http.StatusBadRequest, err
	}
	packed, err := event.Compress(body)
	if err != nil {
		return id, http.StatusRequestEntityTooLarge, err
	}
	now := h.Now().UTC()
	e := event.Event{Provider: name, ID: id, Body: packed, Headers: p.Forward(r.Header), ReceivedAt: now}
	if err := h.send(r.Context(), e.NewRound(now)); err != nil {
		return id, http.StatusInternalServerError, err
	}
	return id, http.StatusOK, nil
}

func (h *Handler) send(ctx context.Context, m event.Message) error {
	ctx, span := tracing.Start(ctx, "send", trace.WithSpanKind(trace.SpanKindProducer))
	defer span.End()
	m.Trace = tracing.Carry(ctx)
	return h.Queue.Send(ctx, m)
}
