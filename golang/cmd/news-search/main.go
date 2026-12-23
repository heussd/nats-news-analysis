// news-search serves a web page and a REST API for the hybrid (semantic and keyword) search
// over the news in Qdrant. It only reads, and keeps no state.
//
// Do not import internal/nats here: its init creates and updates streams.
package main

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/ollama/ollama/api"
	"github.com/ollama/ollama/envconfig"
	"github.com/qdrant/go-client/qdrant"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	listenAddress   = ":8080"
	defaultQdrant   = "http://localhost:6334"
	defaultGRPCPort = 6334
)

//go:embed page.html
var pageHTML []byte

func main() {
	defer tracing.Init("news-search")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	config, err := qdrantConfig(utils.GetEnv("QDRANT_SERVER", defaultQdrant))
	if err != nil {
		panic(err)
	}
	store, err := qdrant.NewClient(config)
	if err != nil {
		panic(err)
	}
	defer store.Close()

	search := searcher{
		store:      store,
		collection: utils.GetEnv("QDRANT_COLLECTION", "news"),
		// No tracing transport: the "embed" span already stands for the call to Ollama.
		embedder: api.NewClient(envconfig.Host(), http.DefaultClient),
	}

	serve(ctx, &http.Server{
		Addr:    listenAddress,
		Handler: routes(search),
	})
}

// qdrantConfig reads a server address such as "http://qdrant:6334" (the gRPC port).
func qdrantConfig(server string) (*qdrant.Config, error) {
	address, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	if address.Hostname() == "" {
		return nil, errors.New("QDRANT_SERVER must be a URL such as " + defaultQdrant)
	}

	port := defaultGRPCPort
	if address.Port() != "" {
		port, err = strconv.Atoi(address.Port())
	}
	if err != nil {
		return nil, err
	}

	return &qdrant.Config{
		Host:                   address.Hostname(),
		Port:                   port,
		UseTLS:                 address.Scheme == "https",
		PoolSize:               1,
		SkipCompatibilityCheck: true,
	}, nil
}

func serve(
	ctx context.Context,
	server *http.Server,
) {
	go func() {
		<-ctx.Done()
		if err := server.Shutdown(context.Background()); err != nil {
			slog.ErrorContext(ctx, "Failed to shut down", "error", err)
		}
	}()

	slog.InfoContext(ctx, "Listening", "address", server.Addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		panic(err)
	}
}

func routes(search searcher) http.Handler {
	mux := http.NewServeMux()
	handle := func(
		pattern string,
		handler http.HandlerFunc,
	) {
		mux.Handle(pattern, otelhttp.NewHandler(handler, pattern))
	}
	handle("GET /health", health)
	handle("GET /{$}", home)
	handle("GET /search", searchGet(search))
	handle("POST /search", searchPost(search))
	return mux
}

func health(
	w http.ResponseWriter,
	r *http.Request,
) {
	writeJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok"})
}

func home(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(pageHTML); err != nil {
		slog.ErrorContext(r.Context(), "Failed to send page", "error", err)
	}
}
