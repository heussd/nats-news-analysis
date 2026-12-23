package main

import (
	"context"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/cloudtextfile"
	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	urls     = utils.GetEnv("URLS_URL", "")
	waitTime = time.Hour * 2
)

var publishSubject = "feed-urls"

func main() {
	defer tracing.Init("feed-feeder")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	nats.WaitFor(publishSubject)

	for {
		lines, _, err := cloudtextfile.CachedCloudTextFile(urls)
		if err != nil {
			panic(err)
		}

		for _, line := range lines {

			stripped := strings.TrimSpace(line)
			if stripped == "" {
				continue
			}

			u, err := url.ParseRequestURI(stripped)
			if err != nil || u.Scheme == "" || u.Host == "" {
				slog.WarnContext(ctx, "Invalid url", "url", stripped)
				continue
			}

			slog.InfoContext(ctx, "Publishing url", "url", u.String())
			// ctx carries no span: every feed URL starts its own trace.
			if _, err = nats.Publish(
				ctx,
				model.Feed{
					Url: u.String(),
				},
				func(npo *nats.NatsPublishOpts) {
					npo.Subject = publishSubject
					npo.NatsMessageID = u.String()
				},
			); err != nil {
				panic(err)
			}
		}

		slog.InfoContext(ctx, "Waiting", "duration", waitTime)
		select {
		case <-time.After(waitTime):
		case <-ctx.Done():
			return
		}
	}
}
