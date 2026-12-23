package main

import (
	"context"
	"fmt"
	"log/slog"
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
)

var (
	subscribeSubject = utils.GetEnv("NATS_SUBSCRIBE_SUBJECT", "news.*")
	consumerName     = utils.GetEnv("NATS_CONSUMER", "keyword-matcher")
	publishSubject   = utils.GetEnv("NATS_PUBLISH_SUBJECT", "matches")
)

const maxContentChars = 1000

func main() {
	defer tracing.Init("keyword-matcher")()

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
				slog.ErrorContext(ctx, "Failed to match keywords", "error", err)
				return
			}
			matchingTime := time.Since(matchingStart)

			if len(matched) > 0 {
				_, err := queue.Publish(
					ctx,
					model.Match{
						Url:      news.URL,
						Keywords: matched,
						News:     *news,
					},
					queue.PublishSubject(publishSubject),
					queue.MessageID(news.URL),
				)
				if err != nil {
					tracing.Error(ctx, err)
					slog.ErrorContext(ctx, "Failed to publish match", "error", err)
				}
			}

			slog.InfoContext(
				ctx,
				"Analysis complete",
				"match", len(matched) > 0,
				"fulltext-length", len(text),
				"keyword-matching-duration-ms", matchingTime.Milliseconds(),
			)
		},
		queue.SubscribeSubject(subscribeSubject),
		queue.SubscribeConsumer(consumerName),
	)
	if err != nil {
		panic(err)
	}
}
