// Package tracing sets up OpenTelemetry tracing (OTLP/HTTP export) and provides
// small helpers shared by all services.
//
// Export is only enabled when OTEL_EXPORTER_OTLP_ENDPOINT (or
// OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) is set; otherwise spans are no-ops, but
// trace context is still propagated through NATS headers.
package tracing

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func init() {
	// Set early so propagation works even before/without Init.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
}

// Init configures the global tracer provider. serviceName is used unless
// OTEL_SERVICE_NAME overrides it. The returned function flushes pending spans.
func Init(serviceName string) (shutdown func()) {
	noop := func() {}
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" {
		return noop
	}

	ctx := context.Background()
	exporter, err := otlptracehttp.New(ctx) // endpoint etc. are read from OTEL_* env vars
	if err != nil {
		fmt.Printf("tracing disabled, cannot create OTLP exporter: %v\n", err)
		return noop
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(attribute.String("service.name", serviceName)),
		resource.WithFromEnv(), // OTEL_SERVICE_NAME, OTEL_RESOURCE_ATTRIBUTES
		resource.WithTelemetrySDK(),
		resource.WithHost(),
	)
	if err != nil {
		fmt.Printf("tracing: incomplete resource: %v\n", err)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(urlProcessor{}),
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)

	fmt.Printf("Tracing enabled for %s\n", serviceName)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tp.Shutdown(ctx)
	}
}

// Transport wraps base (or http.DefaultTransport if nil) so that outgoing
// requests create client spans ("<METHOD> <peer>") and carry the trace context.
// peer names the called service; it is set as peer.service so Tempo's service
// graph shows it as its own node.
func Transport(base http.RoundTripper, peer string) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return otelhttp.NewTransport(base,
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + peer
		}),
		otelhttp.WithSpanOptions(trace.WithAttributes(attribute.String("peer.service", peer))),
	)
}

// TraceID returns the trace ID of the span in ctx, or "" if there is none.
func TraceID(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		return sc.TraceID().String()
	}
	return ""
}

// Error records err on the span in ctx and marks the span as failed.
func Error(ctx context.Context, err error) {
	span := trace.SpanFromContext(ctx)
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

// URLAttribute is set on every span that belongs to the processing of one URL
// (feed, article or news), so it can be found with TraceQL: { span.url = "..." }
const URLAttribute = "url"

type urlKey struct{}

// WithURL marks ctx as belonging to url. All spans started from the returned
// context (incl. HTTP client spans) get the URLAttribute. The URL is kept
// in-process only and is not sent to other services.
func WithURL(ctx context.Context, url string) context.Context {
	if url == "" {
		return ctx
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String(URLAttribute, url))
	return context.WithValue(ctx, urlKey{}, url)
}

// urlProcessor copies the URL from the context onto each started span.
type urlProcessor struct{}

func (urlProcessor) OnStart(parent context.Context, s sdktrace.ReadWriteSpan) {
	if url, ok := parent.Value(urlKey{}).(string); ok {
		s.SetAttributes(attribute.String(URLAttribute, url))
	}
}
func (urlProcessor) OnEnd(sdktrace.ReadOnlySpan)      {}
func (urlProcessor) Shutdown(context.Context) error   { return nil }
func (urlProcessor) ForceFlush(context.Context) error { return nil }
