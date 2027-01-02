package tracing_test

import (
	"testing"

	"github.com/guttovms/insiste/internal/tracing"
	"github.com/guttovms/insiste/internal/tracing/tracingtest"
	"go.opentelemetry.io/otel/trace"
)

func TestALinkSurvivesTheQueue(t *testing.T) {
	recorder := tracingtest.Record(t)
	ctx, sent := tracing.Start(t.Context(), "send")
	carried := tracing.Carry(ctx)
	sent.End()

	_, later := tracing.Start(t.Context(), "deliver", trace.WithLinks(tracing.Link(carried)))
	later.End()
	links := tracingtest.Named(recorder, "deliver")[0].Links()
	if len(links) != 1 || links[0].SpanContext.SpanID() != sent.SpanContext().SpanID() || links[0].SpanContext.TraceID() != sent.SpanContext().TraceID() {
		t.Fatalf("got %+v, want a link to %v", links, sent.SpanContext())
	}
}

func TestNothingIsCarriedWhenTracingIsOff(t *testing.T) {
	ctx, span := tracing.Start(t.Context(), "send")
	defer span.End()
	if got := tracing.Carry(ctx); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestABadLinkIsIgnored(t *testing.T) {
	recorder := tracingtest.Record(t)
	for _, carried := range []string{"", "not a trace"} {
		_, span := tracing.Start(t.Context(), "deliver", trace.WithLinks(tracing.Link(carried)))
		span.End()
	}
	for _, span := range tracingtest.Named(recorder, "deliver") {
		if len(span.Links()) != 0 {
			t.Fatalf("got %+v", span.Links())
		}
	}
}
