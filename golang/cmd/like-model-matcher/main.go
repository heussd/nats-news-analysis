package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/likemodel"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	subscribeSubject = utils.GetEnv("NATS_SUBSCRIBE_SUBJECT", "news.*")
	consumerName     = utils.GetEnv("NATS_CONSUMER", "like-model-matcher")
	publishSubject   = utils.GetEnv("NATS_PUBLISH_SUBJECT", "matches")
)

func main() {
	defer tracing.Init("like-model-matcher")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := queue.Subscribe(
		ctx,
		func(ctx context.Context, news *model.News) {
			text := fmt.Sprintf("%s %s %s", news.Title, news.Description, news.ContentRawText)

			matchingStart := time.Now()
			var liked bool
			var err error
			if liked, err = likemodel.Classify(ctx, text); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to classify text", "error", err)
				return
			}
			matchingTime := time.Since(matchingStart)

			if liked {
				_, err := queue.Publish(
					ctx,
					model.Match{
						Url: news.URL,
						Keywords: []model.Keyword{
							{
								Text: "# Like Model",
							},
						},
						News: *news,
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
				"match", liked,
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
