package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/keywords"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/internal/truncate"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

var (
	subscribeSubject = utils.GetEnv("NATS_SUBSCRIBE_SUBJECT", "news.*")
	consumerName     = utils.GetEnv("NATS_CONSUMER", "keyword-matcher")
	publishSubject   = utils.GetEnv("NATS_PUBLISH_SUBJECT", "match-urls")
)

const maxContentChars = 1000

func main() {
	defer tracing.Init("keyword-matcher")()

	// UNIX Time is faster and smaller than most timestamps
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := log.With().
		Str("service", "keyword-matcher-go").
		Logger()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := queue.Subscribe(
		ctx,
		func(ctx context.Context, news *model.News) {
			text := fmt.Sprintf("%s %s %s", news.Title, news.Description, truncate.AtSentence(news.ContentRawText, maxContentChars))

			matchingStart := time.Now()
			var matched []model.Keyword
			var err error
			if matched, err = keywords.Match(text); err != nil {
				tracing.Error(ctx, err)
				logger.Error().Err(err).Str("trace_id", tracing.TraceID(ctx)).Msg("Failed to match keywords")
				return
			}
			matchingTime := time.Since(matchingStart)

			if len(matched) > 0 {
				_, err := queue.Publish(
					ctx,
					model.Match{
						Url:      news.URL,
						Keywords: matched,
					},
					queue.PublishSubject(publishSubject),
					queue.MessageID(news.URL),
				)
				if err != nil {
					tracing.Error(ctx, err)
					logger.Error().Err(err).Str("trace_id", tracing.TraceID(ctx)).Msg("Failed to publish match")
				}
			}

			logger.Info().
				Str("trace_id", tracing.TraceID(ctx)).
				Bool("match", len(matched) > 0).
				Int("fulltext-length", len(text)).
				Int64("keyword-matching-duration-ms", matchingTime.Milliseconds()).
				Msg("Analysis complete")
		},
		queue.SubscribeSubject(subscribeSubject),
		queue.SubscribeConsumer(consumerName),
	)
	if err != nil {
		panic(err)
	}
}
