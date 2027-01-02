package tracing

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const field = "traceparent"

var format propagation.TraceContext

func Start(ctx context.Context, name string, options ...trace.SpanStartOption) (context.Context, trace.Span) {
	return otel.Tracer("github.com/guttovms/insiste").Start(ctx, name, options...)
}

// Carry writes the current step as text, or nothing when tracing is off.
func Carry(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	format.Inject(ctx, carrier)
	return carrier[field]
}

func Link(carried string) trace.Link {
	return trace.LinkFromContext(format.Extract(context.Background(), propagation.MapCarrier{field: carried}))
}
