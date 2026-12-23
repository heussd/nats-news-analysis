// news-indexer embeds news in batches and stores them in Qdrant.
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/model"
	queue "github.com/heussd/nats-news-analysis/internal/nats"
	"github.com/heussd/nats-news-analysis/internal/newsindex"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/internal/vectorsearch"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/ollama/ollama/api"
	"github.com/ollama/ollama/envconfig"
	"github.com/qdrant/go-client/qdrant"
)

var (
	subscribeSubject = utils.GetEnv("NATS_SUBSCRIBE_SUBJECT", "news.*")
	consumerName     = utils.GetEnv("NATS_CONSUMER", "indexer")
)

func main() {
	defer tracing.Init("news-indexer")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	config, err := vectorsearch.Config(utils.GetEnv("QDRANT_SERVER", vectorsearch.DefaultServer))
	if err != nil {
		panic(err)
	}
	store, err := qdrant.NewClient(config)
	if err != nil {
		panic(err)
	}
	defer store.Close()

	index := newsindex.Indexer{
		Store:      store,
		Collection: utils.GetEnv("QDRANT_COLLECTION", "news"),
		// No tracing transport: the "embed" span already stands for the call to Ollama.
		Embedder: api.NewClient(envconfig.Host(), http.DefaultClient),
	}

	err = queue.SubscribeBatch(
		ctx,
		func(ctx context.Context, news []*model.News) error {
			return index.Index(ctx, news)
		},
		queue.SubscribeSubject(subscribeSubject),
		queue.SubscribeConsumer(consumerName),
		queue.DeliverAll(),
		queue.FilterSubject(subscribeSubject),
	)
	if err != nil {
		panic(err)
	}
}
