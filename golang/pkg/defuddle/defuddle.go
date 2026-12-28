package defuddle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/heussd/nats-news-analysis/internal/htmlsanitise"
	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/pkg/defuddle")

var DefuddleServer = utils.GetEnv("DEFUDDLE_SERVER", "http://loadbalancer:80")

func init() {
	slog.Info("Using Defuddle server", "server", DefuddleServer)
	for {
		resp, err := http.Get(DefuddleServer + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		slog.Info("Waiting for Defuddle server", "server", DefuddleServer, "error", err)
		time.Sleep(5 * time.Second)
	}
}

// Above nginx's default proxy_read_timeout (60s), so the loadbalancer answers first;
// still bounds requests when DEFUDDLE_SERVER points directly at defuddle.
var client = &http.Client{Timeout: 90 * time.Second, Transport: tracing.Transport(nil, "defuddle")}

const maxAttempts = 3

var errRefused = errors.New("page refused access")

// Defuddle answers 502 for any upstream failure; only its message names the page's status.
var refusedMessage = regexp.MustCompile(`failed with status (401|402|403)\b`)

func RetrieveFullText(ctx context.Context, url string) (news model.News, err error) {
	// One span for the whole extraction (incl. retries); each HTTP attempt is a
	// "POST defuddle" child span.
	ctx, span := tracer.Start(ctx, "defuddle", trace.WithSpanKind(trace.SpanKindInternal))
	defer func() {
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		} else {
			span.SetAttributes(
				attribute.String("defuddle.domain", news.Domain),
				attribute.Int("defuddle.word_count", news.WordCount),
				attribute.Int("defuddle.content_length", len(news.Content)),
			)
		}
		span.End()
	}()

	jsonData := map[string]interface{}{
		"url": url,
		"options": map[string]bool{
			"removeHiddenElements": true,
			"removeLowScoring":     true,
			"removeSmallImages":    true,
			"removeImages":         true,
			"standardize":          true,
			"useAsync":             true,
		},
	}
	jsonBytes, _ := json.Marshal(jsonData)

	var body []byte
	backoff := 2 * time.Second
	for attempt := 1; ; attempt++ {
		span.SetAttributes(attribute.Int("defuddle.attempts", attempt))
		if body, err = parse(ctx, jsonBytes); err == nil {
			break
		}
		span.AddEvent("attempt failed", trace.WithAttributes(
			attribute.Int("attempt", attempt),
			attribute.String("error", err.Error())))
		if attempt == maxAttempts || errors.Is(err, errRefused) {
			return news, fmt.Errorf("failed to retrieve full text after %d attempts: %w", attempt, err)
		}
		slog.WarnContext(ctx, "Defuddle request failed, retrying", "url", url, "backoff", backoff, "error", err)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return news, fmt.Errorf("retrying aborted after %d attempts: %w", attempt, context.Cause(ctx))
		}
		backoff *= 2
	}

	if err = json.Unmarshal(body, &news); err != nil {
		return news, fmt.Errorf("invalid JSON response: %w", err)
	}

	news.ContentRawText = htmlsanitise.Sanitize(news.Content)

	news.URL = url
	return news, nil
}

// parse sends one POST /parse request. The request is built fresh on every call,
// because a request body can only be read once.
func parse(ctx context.Context, jsonBytes []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", DefuddleServer+"/parse", bytes.NewReader(jsonBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Reading the whole body also lets the connection be reused.
	body, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode, body)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	return body, nil
}

// The message has to end in "status code <n>": the Grafana dashboard parses it.
func statusError(statusCode int, body []byte) error {
	if refusedMessage.Match(body) {
		return fmt.Errorf("%w: status code %d", errRefused, statusCode)
	}
	return fmt.Errorf("status code %d", statusCode)
}
