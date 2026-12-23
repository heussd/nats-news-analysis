package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/feed"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
)

var publishSubject = "article-urls"

func main() {
	defer tracing.Init("article-feeder")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := queue.Subscribe(
		ctx,
		func(ctx context.Context, f *model.Feed) {
			feedURL := f.Url

			var articleUrls []string
			var err error
			if articleUrls, err = feed.FetchFeedAndExtractArticleUrls(ctx, feedURL); err != nil {
				tracing.Error(ctx, err)
				slog.ErrorContext(ctx, "Failed to fetch feed", "url", feedURL, "error", err)
				return
			}

			slog.InfoContext(ctx, "Found articles", "count", len(articleUrls), "url", feedURL)
			for _, articleURL := range articleUrls {
				if _, err := queue.Publish(
					ctx,
					model.Article{
						Url: articleURL,
					},
					func(npo *queue.NatsPublishOpts) {
						npo.Subject = publishSubject
						npo.NatsMessageID = articleURL
						npo.PersistDeduplication = true
						// One trace per article (linked to this feed's trace), so a
						// single news item can be followed on its own.
						npo.NewTrace = true
					},
				); err != nil {
					tracing.Error(ctx, err)
					slog.ErrorContext(ctx, "Failed to publish article URL", "url", articleURL, "error", err)
				}
			}
		},
	); err != nil {
		panic(err)
	}
}
