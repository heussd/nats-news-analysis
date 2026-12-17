package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/langdetect"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/defuddle"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/cmd/news-feeder")

func main() {
	defer tracing.Init("news-feeder")()

	// UNIX Time is faster and smaller than most timestamps
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := log.With().
		Str("service", "news-feeder-go").
		Logger()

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
				logger.Error().Err(err).Str("url", url).Str("trace_id", tracing.TraceID(ctx)).Msg("Failed to retrieve full text for url")
				return
			}
			retrievalTime := time.Since(retrievalStart)

			_, langSpan := tracer.Start(ctx, "language detection")
			langPostfix := langdetect.AssignSubjectPostfixBasedOnLanguage(
				news.Content,
			)
			langSpan.SetAttributes(
				attribute.String("language", string(langPostfix)),
				attribute.Int("content_length", len(news.Content)),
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
				logger.Error().Err(err).Str("trace_id", tracing.TraceID(ctx)).Msg("Failed to publish news")
			}

			logger.Info().
				Str("trace_id", tracing.TraceID(ctx)).
				Str("domain", news.Domain).
				Int("fulltext-length", len(news.Content)).
				Int64("retrieval-duration-ms", retrievalTime.Milliseconds()).
				Msg("News feeding complete")
		},
	); err != nil {
		panic(err)
	}
}
