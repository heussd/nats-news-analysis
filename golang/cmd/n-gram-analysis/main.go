package main

import (
	"context"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/ngrams"
	"github.com/heussd/nats-news-analysis/internal/timeseries"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

var (
	subscribeSubject = utils.GetEnv("NATS_SUBSCRIBE_SUBJECT", "news.*")
	consumerName     = "ngram-analysis"
	minimumNGramSize = 1
	maximumNGramSize = 4
)

func main() {
	defer tracing.Init("n-gram-analysis")()

	// UNIX Time is faster and smaller than most timestamps
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := log.With().
		Str("service", "ngram-analysis").
		Logger()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := queue.Subscribe(
		ctx,
		func(ctx context.Context, news *model.News) {
			if !strings.HasPrefix(news.Language, "en") {
				logger.Info().
					Str("language", news.Language).
					Msg("Skipping n-gram analysis for non-English news article")
				return
			}

			ngrams, err := ngrams.ParseAndGenerateStatistics(news, minimumNGramSize, maximumNGramSize)
			if err != nil {
				logger.Error().Err(err).Msgf("Failed to generate n-gram statistics: %v", err)
				tracing.Error(ctx, err)
				return
			}

			if err := timeseries.AddTimeSeriesData(ngrams); err != nil {
				logger.Error().Err(err).Msgf("Failed to add n-gram statistics to time series database: %v", err)
				tracing.Error(ctx, err)
				return
			}

			logger.Info().
				Msg("N-gram statistics generated")
		},
		queue.SubscribeSubject(subscribeSubject),
		queue.SubscribeConsumer(consumerName),
	)
	if err != nil {
		panic(err)
	}
}
