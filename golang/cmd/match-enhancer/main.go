package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/enhance"
	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/internal/truncate"
)

const (
	consumerName = "match-enhancer"
	// Keeps the article within the model's default context window.
	maxContentChars = 8000
)

func main() {
	defer tracing.Init("match-enhancer")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := enhance.WaitForModels(ctx); err != nil {
		return // shutdown while waiting
	}

	if err := queue.Subscribe(
		ctx,
		func(ctx context.Context, match *model.Match) {
			enhanceMatch(ctx, match)
		},
		queue.SubscribeSubject(string(queue.StreamNameMatches)),
		queue.SubscribeConsumer(consumerName),
		queue.DeliverAll(),
	); err != nil {
		panic(err)
	}
}

func enhanceMatch(ctx context.Context, match *model.Match) {
	// Matchers that predate Match.News publish matches without article text.
	if match.News.ContentRawText == "" {
		slog.WarnContext(
			ctx,
			"Skipping match without article text",
			"url", match.Url,
		)
		return
	}

	text := fmt.Sprintf(
		"%s\n\n%s",
		match.News.Title,
		truncate.AtSentence(match.News.ContentRawText, maxContentChars),
	)

	summarisingStart := time.Now()
	analyses := analyseWithEachModel(ctx, text)
	summarisingTime := time.Since(summarisingStart)

	// Interrupted by shutdown: the match is redelivered. Publishing a partial result now would
	// make the stream drop the complete one as a duplicate.
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	if _, err := queue.Publish(
		ctx,
		model.EnhancedMatch{
			Match: *match,
			AI:    analyses,
		},
		queue.PublishSubject(string(queue.StreamNameEnhancedMatches)),
		queue.MessageID(match.Url),
	); err != nil {
		tracing.Error(ctx, err)
		slog.ErrorContext(ctx, "Failed to publish enhanced match", "error", err)
		return
	}

	slog.InfoContext(
		ctx,
		"Match enhanced",
		"analyses", len(analyses),
		"fulltext-length", len(text),
		"summarising-duration-ms", summarisingTime.Milliseconds(),
	)
}

// analyseWithEachModel asks one model after the other, and leaves out those which fail.
func analyseWithEachModel(
	ctx context.Context,
	text string,
) []model.AI {
	var analyses []model.AI
	for _, name := range enhance.Models {
		start := time.Now()
		analysis, err := enhance.Analyse(ctx, name, text)
		if err != nil {
			tracing.Error(ctx, err)
			slog.ErrorContext(ctx, "Failed to enhance match", "model", name, "error", err)
			continue
		}
		slog.InfoContext(
			ctx,
			"Match analysed",
			"model", name,
			"duration-ms", time.Since(start).Milliseconds(),
		)
		analyses = append(analyses, model.AI{
			ModelIdentifier: name,
			Analysis:        analysis,
		})
	}
	return analyses
}
