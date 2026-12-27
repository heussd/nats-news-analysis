package main

import (
	"context"
	"errors"

	"github.com/heussd/nats-news-analysis/internal/newsindex"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/internal/vectorsearch"
	"github.com/ollama/ollama/api"
	"github.com/qdrant/go-client/qdrant"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/cmd/news-search")

// pointStore is the read-only part of qdrant.Client.
type pointStore interface {
	Query(
		ctx context.Context,
		request *qdrant.QueryPoints,
	) ([]*qdrant.ScoredPoint, error)
}

type embedder interface {
	Embed(
		ctx context.Context,
		request *api.EmbedRequest,
	) (*api.EmbedResponse, error)
}

type searcher struct {
	store      pointStore
	embedder   embedder
	collection string
}

type searchResult struct {
	Title    string  `json:"title"`
	Excerpt  string  `json:"excerpt"`
	Author   string  `json:"author"`
	Language string  `json:"language"`
	URL      *string `json:"url"`
	Content  string  `json:"content"`
	Date     *string `json:"date"`
	BaseURL  *string `json:"baseUrl"`
	Host     *string `json:"host"`
	Score    float32 `json:"@search.score"`
}

// backendError marks a failure of Qdrant, as opposed to one of this service.
type backendError struct {
	error
}

func (e backendError) Unwrap() error {
	return e.error
}

var errNotIndexed = errors.New("article is not indexed")

// find returns related news if an article is given (ignoring the query), else ranked news for
// the query, else the newest news of the base URL. A base URL narrows all three.
func (s searcher) find(
	ctx context.Context,
	request searchRequest,
) ([]searchResult, error) {
	if request.Like != "" {
		return s.related(ctx, request)
	}
	if request.Query != "" {
		return s.ranked(ctx, request)
	}
	return s.newest(ctx, request)
}

// ranked fuses a semantic and a keyword (BM25) search.
func (s searcher) ranked(
	ctx context.Context,
	request searchRequest,
) ([]searchResult, error) {
	ctx, span := s.startSpan(ctx, "qdrant search", request.BaseURL, request.Top)
	defer span.End()

	dense, err := s.embed(ctx, request.Query)
	if err != nil {
		return nil, err
	}

	candidates := qdrant.PtrOf(uint64(request.Offset+request.Top) * 2)
	// Filtering inside each prefetch fills the candidates with matching news only.
	filter := siteFilter(request.BaseURL)
	return s.query(ctx, span, request, &qdrant.QueryPoints{
		Prefetch: []*qdrant.PrefetchQuery{
			{
				Query:  qdrant.NewQueryDense(dense),
				Using:  qdrant.PtrOf("dense"),
				Filter: filter,
				Limit:  candidates,
			},
			{
				Query:  qdrant.NewQueryText(&qdrant.TextQuery{Query: request.Query}),
				Using:  qdrant.PtrOf("text"),
				Filter: filter,
				Limit:  candidates,
			},
		},
		Query: qdrant.NewQueryFusion(qdrant.Fusion_RRF),
	})
}

// related returns the news closest to the indexed article; Qdrant leaves out the article itself.
func (s searcher) related(
	ctx context.Context,
	request searchRequest,
) ([]searchResult, error) {
	ctx, span := s.startSpan(ctx, "qdrant related", request.BaseURL, request.Top)
	defer span.End()
	span.SetAttributes(attribute.String("qdrant.like_url", request.Like))

	id := qdrant.NewIDUUID(newsindex.PointID(request.Like))
	results, err := s.query(ctx, span, request, &qdrant.QueryPoints{
		Query:  qdrant.NewQueryID(id),
		Using:  qdrant.PtrOf("dense"),
		Filter: siteFilter(request.BaseURL),
	})
	// Qdrant answers NotFound for an unknown point, and also before the collection exists.
	if status.Code(err) == codes.NotFound {
		return nil, errNotIndexed
	}
	return results, err
}

func (s searcher) newest(
	ctx context.Context,
	request searchRequest,
) ([]searchResult, error) {
	ctx, span := s.startSpan(ctx, "qdrant query_by_base_url", request.BaseURL, request.Top)
	defer span.End()

	return s.query(ctx, span, request, &qdrant.QueryPoints{
		Query: qdrant.NewQueryOrderBy(&qdrant.OrderBy{
			Key:       "date",
			Direction: qdrant.PtrOf(qdrant.Direction_Desc),
		}),
		Filter: siteFilter(request.BaseURL),
	})
}

// siteFilter accepts both "https://github.com" (baseUrl) and "github.com" (host).
// It returns nil, which filters nothing, for an empty site.
func siteFilter(site string) *qdrant.Filter {
	if site == "" {
		return nil
	}
	return &qdrant.Filter{
		Should: []*qdrant.Condition{
			qdrant.NewMatch("baseUrl", site),
			qdrant.NewMatch("host", site),
		},
	}
}

func (s searcher) startSpan(
	ctx context.Context,
	name string,
	baseURL string,
	limit int,
) (context.Context, trace.Span) {
	// peer.service makes Qdrant its own node in Tempo's service graph.
	return tracer.Start(ctx, name,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("peer.service", "qdrant"),
			attribute.String("db.system.name", "qdrant"),
			attribute.String("db.collection.name", s.collection),
			attribute.String("qdrant.base_url", baseURL),
			attribute.Int("qdrant.limit", limit),
		),
	)
}

// query adds the parts common to all searches to points and runs it.
func (s searcher) query(
	ctx context.Context,
	span trace.Span,
	request searchRequest,
	points *qdrant.QueryPoints,
) ([]searchResult, error) {
	points.CollectionName = s.collection
	points.Limit = qdrant.PtrOf(uint64(request.Top))
	points.Offset = qdrant.PtrOf(uint64(request.Offset))
	// "text" (title, excerpt and content) only exists for BM25 scoring; results leave it out.
	points.WithPayload = qdrant.NewWithPayloadExclude("text")

	found, err := s.store.Query(ctx, points)
	if err != nil {
		tracing.Error(ctx, err)
		return nil, backendError{err}
	}
	span.SetAttributes(attribute.Int("qdrant.result_count", len(found)))

	results := make([]searchResult, 0, len(found))
	for _, point := range found {
		results = append(results, toResult(point))
	}
	return results, nil
}

func (s searcher) embed(
	ctx context.Context,
	query string,
) ([]float32, error) {
	// peer.service makes Ollama its own node in Tempo's service graph.
	ctx, span := tracer.Start(ctx, "embed",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("peer.service", "ollama"),
			attribute.String("gen_ai.operation.name", "embeddings"),
			attribute.String("gen_ai.request.model", vectorsearch.EmbeddingModel),
		),
	)
	defer span.End()

	response, err := s.embedder.Embed(ctx, &api.EmbedRequest{
		Model: vectorsearch.EmbeddingModel,
		Input: vectorsearch.QueryPrompt + query,
	})
	if err != nil {
		tracing.Error(ctx, err)
		return nil, err
	}
	if len(response.Embeddings) == 0 {
		return nil, errors.New("Ollama returned no embedding")
	}
	return response.Embeddings[0], nil
}

func toResult(point *qdrant.ScoredPoint) searchResult {
	payload := point.GetPayload()
	return searchResult{
		Title:    payload["title"].GetStringValue(),
		Excerpt:  payload["excerpt"].GetStringValue(),
		Author:   payload["author"].GetStringValue(),
		Language: payload["language"].GetStringValue(),
		URL:      optionalString(payload["url"]),
		Content:  payload["content"].GetStringValue(),
		Date:     optionalString(payload["date"]),
		BaseURL:  optionalString(payload["baseUrl"]),
		Host:     optionalString(payload["host"]),
		Score:    point.GetScore(),
	}
}

// optionalString returns nil, written as JSON null, for a missing or non-string value.
func optionalString(value *qdrant.Value) *string {
	text, isString := value.GetKind().(*qdrant.Value_StringValue)
	if !isString {
		return nil
	}
	return &text.StringValue
}
