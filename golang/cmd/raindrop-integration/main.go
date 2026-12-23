package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/nats"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/raindrop"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var subject = utils.GetEnv("NATS_SUBJECT", string(nats.StreamNameEnhancedMatches))

func main() {
	defer tracing.Init("raindrop-integration")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := queue.Subscribe(
		ctx,
		func(ctx context.Context, match *model.EnhancedMatch) {
			slog.InfoContext(ctx, "Received match from queue", "url", match.Url)

			var id int
			var err error
			if id, err = raindrop.Add(ctx, match); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to add to Raindrop", "error", err)
				return
			}

			bookmark := model.Bookmark{
				EnhancedMatch: *match,
				RaindropID:    id,
			}
			if _, err := queue.Publish(
				ctx,
				bookmark,
				queue.PublishSubject(string(queue.StreamNameBookmarks)),
				queue.MessageID(match.Url),
			); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to publish bookmark", "error", err)
				return
			}

			slog.InfoContext(ctx, "Added to Raindrop", "raindrop_id", id)
		},
		queue.SubscribeSubject(subject),
		queue.SubscribeStream(subject),
	); err != nil {
		panic(err)
	}
}
