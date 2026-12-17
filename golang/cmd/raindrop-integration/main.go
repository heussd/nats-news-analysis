package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/raindrop"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var subject = utils.GetEnv("NATS_SUBJECT", "match-urls")

func main() {
	defer tracing.Init("raindrop-integration")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := queue.Subscribe(
		ctx,
		func(ctx context.Context, match *model.Match) {
			fmt.Printf("Received match from queue %s\n", match.Url)

			if err := raindrop.Add(ctx, match); err != nil {
				tracing.Error(ctx, err)
				fmt.Printf("received error from raindrop: %v\n", err)
			} else {
				fmt.Printf("added to Raindrop: %s\n	", match.Url)
			}
		},
		queue.SubscribeSubject(subject),
		queue.SubscribeStream(subject),
	); err != nil {
		panic(err)
	}
}
