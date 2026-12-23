package tracing

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.opentelemetry.io/otel"
)

func TestInitSendsLogsWithTraceContextViaOTLP(t *testing.T) {
	var mutex sync.Mutex
	var logBodies [][]byte
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mutex.Lock()
		defer mutex.Unlock()
		if r.URL.Path == "/v1/logs" {
			logBodies = append(logBodies, body)
		}
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "none")

	shutdown := Init("test-service")
	ctx, span := otel.Tracer("test").Start(context.Background(), "test span")
	slog.InfoContext(ctx, "hello collector")
	span.End()
	shutdown()

	traceID := span.SpanContext().TraceID()
	mutex.Lock()
	defer mutex.Unlock()
	received := bytes.Join(logBodies, nil)
	assert.Contains(t, string(received), "hello collector")
	assert.True(t, bytes.Contains(received, traceID[:]), "log record carries the trace ID")
	assert.Contains(t, string(received), "test-service")
}
