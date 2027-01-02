package export

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
)

const limit = time.Second

// Start sends traces to OTEL_EXPORTER_OTLP_ENDPOINT. A failure costs the trace, never the notice,
// so it is only a warning: the alarms count every line with the level ERROR.
func Start(ctx context.Context, service string, log *slog.Logger) (stop func(), err error) {
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(limit), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{}))
	if err != nil {
		return nil, err
	}
	warn := func(err error) { log.Warn("tracing", "error", err) }
	otel.SetErrorHandler(otel.ErrorHandlerFunc(warn))
	provider := sdk.NewTracerProvider(
		sdk.WithBatcher(exporter, sdk.WithBatchTimeout(limit)),
		sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
	)
	otel.SetTracerProvider(provider)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		if err := provider.Shutdown(ctx); err != nil {
			warn(err)
		}
	}, nil
}
