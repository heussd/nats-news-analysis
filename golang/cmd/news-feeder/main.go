package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/langdetect"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/defuddle"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/cmd/news-feeder")

func main() {
	defer tracing.Init("news-feeder")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := queue.Subscribe(
		ctx,
		func(ctx context.Context, article *model.Article) {
			url := article.Url
			var news model.News
			var err error

			retrievalStart := time.Now()
			if news, err = defuddle.RetrieveFullText(ctx, url); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to retrieve full text for url", "url", url, "error", err)
				return
			}
			retrievalTime := time.Since(retrievalStart)

			_, langSpan := tracer.Start(ctx, "language detection")
			langPostfix := langdetect.AssignSubjectPostfixBasedOnLanguage(
				news.ContentRawText,
			)
			langSpan.SetAttributes(
				attribute.String("language", string(langPostfix)),
				attribute.Int("content_length", len(news.ContentRawText)),
			)
			langSpan.End()
			news.Language = string(langPostfix)

			if _, err := queue.Publish(
				ctx,
				news,
				queue.PublishSubject(fmt.Sprintf("news.%s", langPostfix)),
				queue.MessageID(url),
			); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to publish news", "error", err)
			}

			slog.InfoContext(
				ctx,
				"News feeding complete",
				"domain", news.Domain,
				"fulltext-length", len(news.Content),
				"retrieval-duration-ms", retrievalTime.Milliseconds(),
			)
		},
	); err != nil {
		panic(err)
	}
}
