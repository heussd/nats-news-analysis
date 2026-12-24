// message-browser serves the bookmarks stream as a web page, latest first.
// It only reads: no consumer, no acks, no state. The position is the URL's "before" sequence.
//
// Do not import internal/nats here: its init creates and updates streams.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/nats-io/nats.go"
	"github.com/yuin/goldmark"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	// The stream name is that of internal/nats.
	streamName    = "bookmarks"
	pageSize      = 50
	listenAddress = ":8080"
	readTimeout   = 10 * time.Second
)

//go:embed page.html
var pageHTML string

// newsSearchURL is where the visitor's browser reaches news-search.
var newsSearchURL = utils.GetEnv("NEWS_SEARCH_URL", "http://localhost:8001")

var page = template.Must(template.New("page").Funcs(template.FuncMap{
	"markdown":     markdown,
	"markdownLine": markdownLine,
	"newsSearchURL": func() string {
		return newsSearchURL
	},
}).Parse(pageHTML))

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/cmd/message-browser")

// messageStore is the read-only part of nats.JetStreamContext.
type messageStore interface {
	StreamInfo(
		stream string,
		opts ...nats.JSOpt,
	) (*nats.StreamInfo, error)
	GetMsg(
		name string,
		seq uint64,
		opts ...nats.JSOpt,
	) (*nats.RawStreamMsg, error)
}

type article struct {
	Seq uint64
	// Saved is when the bookmark entered the stream; the page groups by its day.
	Saved time.Time
	// ReadID identifies the article in the browser's read marks.
	ReadID    string
	URL       string
	Published string
	News      model.News
	// Bookmark is nil if the message cannot be decoded.
	Bookmark *model.Bookmark
	// Analyses holds one entry per model which analysed the bookmark.
	Analyses []model.AI
	// Undecodable holds the raw payload if it does not fit the feed's model.
	Undecodable string
}

type pageData struct {
	Articles []article
	// Before is the cursor to the next older page, 0 if there is none.
	Before uint64
}

func main() {
	defer tracing.Init("message-browser")()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connection, err := nats.Connect(
		utils.GetEnv("NATS_URL", nats.DefaultURL),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		panic(err)
	}
	defer connection.Close()

	store, err := connection.JetStream()
	if err != nil {
		panic(err)
	}

	serve(ctx, &http.Server{
		Addr:    listenAddress,
		Handler: otelhttp.NewHandler(routes(store), "browse"),
	})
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

func routes(store messageStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", browse(store))
	mux.Handle("GET /bookmarks", http.RedirectHandler("/", http.StatusMovedPermanently))
	return mux
}

func browse(store messageStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		before, err := parseBefore(r.URL.Query().Get("before"))
		if err != nil {
			http.Error(w, "before must be a sequence number", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
		defer cancel()

		data, err := readPage(ctx, store, before)
		if err != nil {
			tracing.Error(ctx, err)
			slog.ErrorContext(ctx, "Failed to read stream", "error", err)
			http.Error(w, "cannot read from NATS", http.StatusBadGateway)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(w, data); err != nil {
			tracing.Error(ctx, err)
			slog.ErrorContext(ctx, "Failed to render page", "error", err)
		}
	}
}

// parseBefore returns 0, meaning "start at the latest message", for an empty value.
func parseBefore(value string) (uint64, error) {
	if value == "" {
		return 0, nil
	}
	return strconv.ParseUint(value, 10, 64)
}

// readPage collects up to pageSize messages older than before, latest first.
// JetStream cannot deliver in reverse, so it walks down the sequence numbers.
func readPage(
	ctx context.Context,
	store messageStore,
	before uint64,
) (pageData, error) {
	ctx, span := tracer.Start(ctx, "read "+streamName,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.operation.type", "receive"),
			attribute.String("messaging.destination.name", streamName),
			attribute.String("peer.service", "nats"),
		),
	)
	defer span.End()

	start := time.Now()
	data := pageData{}
	info, err := store.StreamInfo(streamName, nats.Context(ctx))
	if errors.Is(err, nats.ErrStreamNotFound) {
		return data, nil // nothing was published yet
	}
	if err != nil {
		return pageData{}, err
	}

	first := max(info.State.FirstSeq, 1)
	next := info.State.LastSeq + 1
	if before != 0 {
		next = min(next, before)
	}

	for len(data.Articles) < pageSize && next > first {
		low := max(first, next-min(next, pageSize))
		window, err := readWindow(ctx, store, low, next)
		if err != nil {
			return pageData{}, err
		}
		data.Articles = append(data.Articles, window...)
		next = low
	}
	data.Articles = data.Articles[:min(len(data.Articles), pageSize)]
	data.Before = olderCursor(data.Articles, first)

	slog.InfoContext(
		ctx,
		"Page read",
		"stream", streamName,
		"before", before,
		"messages", len(data.Articles),
		"read-duration-ms", time.Since(start).Milliseconds(),
	)
	return data, nil
}

func olderCursor(
	articles []article,
	first uint64,
) uint64 {
	if len(articles) == 0 {
		return 0
	}
	oldest := articles[len(articles)-1].Seq
	if oldest <= first {
		return 0
	}
	return oldest
}

// readWindow returns the messages with low <= sequence < high, latest first.
func readWindow(
	ctx context.Context,
	store messageStore,
	low uint64,
	high uint64,
) ([]article, error) {
	messages := make([]*nats.RawStreamMsg, high-low)
	failures := make([]error, high-low)

	var reads sync.WaitGroup
	for i := range messages {
		reads.Go(func() {
			messages[i], failures[i] = store.GetMsg(streamName, high-1-uint64(i), nats.Context(ctx))
		})
	}
	reads.Wait()

	return toArticles(messages, failures)
}

func toArticles(
	messages []*nats.RawStreamMsg,
	failures []error,
) ([]article, error) {
	articles := make([]article, 0, len(messages))
	for i, message := range messages {
		if errors.Is(failures[i], nats.ErrMsgNotFound) {
			continue // deleted or expired
		}
		if failures[i] != nil {
			return nil, failures[i]
		}
		articles = append(articles, toArticle(message))
	}
	return articles, nil
}

func toArticle(message *nats.RawStreamMsg) article {
	result := article{
		Seq:   message.Sequence,
		Saved: message.Time.UTC(),
	}
	if err := decodeBookmark(message.Data, &result); err != nil {
		slog.Warn("Undecodable message", "stream", streamName, "seq", message.Sequence, "error", err)
		result.Undecodable = string(message.Data)
		return result
	}
	result.Published = formatPublished(
		result.News.DatePublished,
		time.Now().Year(),
	)
	return result
}

func decodeBookmark(
	data []byte,
	result *article,
) error {
	var bookmark model.Bookmark
	if err := json.Unmarshal(data, &bookmark); err != nil {
		return err
	}
	result.Bookmark = &bookmark
	result.News = bookmark.News
	result.URL = bookmark.Url
	result.ReadID = "raindrop:" + strconv.Itoa(bookmark.RaindropID)
	// Too short answers are filler; without them the page shows the news itself.
	result.Analyses = slices.DeleteFunc(bookmark.AI, model.AI.TooShort)
	return nil
}

// markdown renders a text field written by the LLM. goldmark drops raw HTML and dangerous links.
func markdown(text string) (template.HTML, error) {
	var rendered bytes.Buffer
	if err := goldmark.Convert([]byte(text), &rendered); err != nil {
		return "", err
	}
	return template.HTML(rendered.String()), nil
}

// markdownLine is markdown without the surrounding paragraph, for headings and list items.
func markdownLine(text string) (template.HTML, error) {
	rendered, err := markdown(text)
	line := strings.TrimSuffix(strings.TrimPrefix(string(rendered), "<p>"), "</p>\n")
	return template.HTML(line), err
}

// formatPublished keeps the value as it is if it is in none of the known formats.
func formatPublished(
	published string,
	currentYear int,
) string {
	layouts := []string{
		time.RFC3339,
		time.DateOnly,
		"on Monday January 2, 2006 @03:04PM", // Slashdot
	}
	for _, layout := range layouts {
		if date, err := time.Parse(layout, published); err == nil {
			return formatDate(date, currentYear)
		}
	}
	return published
}

// formatDate leaves out the current year.
func formatDate(
	date time.Time,
	currentYear int,
) string {
	if date.Year() == currentYear {
		return date.Format("2 Jan")
	}
	return date.Format("2 Jan 2006")
}
