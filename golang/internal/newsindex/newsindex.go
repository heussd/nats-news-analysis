// Package newsindex embeds news and stores them in Qdrant.
package newsindex

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/internal/truncate"
	"github.com/heussd/nats-news-analysis/internal/vectorsearch"
	"github.com/ollama/ollama/api"
	"github.com/qdrant/go-client/qdrant"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// maxEmbeddedChars limits what is embedded, not what is stored: beyond the model's
// context, Ollama silently cuts the input down to about this length anyway.
const maxEmbeddedChars = 8000

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/internal/newsindex")

// PointStore is the part of qdrant.Client needed to index.
type PointStore interface {
	CollectionExists(
		ctx context.Context,
		collection string,
	) (bool, error)
	CreateCollection(
		ctx context.Context,
		request *qdrant.CreateCollection,
	) error
	CreateFieldIndex(
		ctx context.Context,
		request *qdrant.CreateFieldIndexCollection,
	) (*qdrant.UpdateResult, error)
	Upsert(
		ctx context.Context,
		request *qdrant.UpsertPoints,
	) (*qdrant.UpdateResult, error)
}

type Embedder interface {
	Embed(
		ctx context.Context,
		request *api.EmbedRequest,
	) (*api.EmbedResponse, error)
}

type Indexer struct {
	Store      PointStore
	Embedder   Embedder
	Collection string
}

// Index embeds and upserts all news with a URL, each in one request.
func (i Indexer) Index(
	ctx context.Context,
	news []*model.News,
) error {
	// peer.service makes Qdrant its own node in Tempo's service graph.
	ctx, span := tracer.Start(ctx, "qdrant index",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("peer.service", "qdrant"),
			attribute.String("db.system.name", "qdrant"),
			attribute.String("db.collection.name", i.Collection),
			attribute.Int("qdrant.document_count", len(news)),
		),
	)
	defer span.End()

	indexable := withURL(news)
	span.SetAttributes(attribute.Int("qdrant.point_count", len(indexable)))
	if len(indexable) == 0 {
		return nil
	}

	err := i.upsert(ctx, indexable)
	if err != nil {
		tracing.Error(ctx, err)
		return err
	}
	slog.InfoContext(ctx, "Indexed news", "count", len(indexable))
	return nil
}

func withURL(news []*model.News) []*model.News {
	indexable := make([]*model.News, 0, len(news))
	for _, item := range news {
		if item.URL != "" {
			indexable = append(indexable, item)
		}
	}
	return indexable
}

func (i Indexer) upsert(
	ctx context.Context,
	news []*model.News,
) error {
	vectors, err := i.embed(ctx, news)
	if err != nil {
		return err
	}
	if err := i.ensureCollection(ctx, len(vectors[0])); err != nil {
		return err
	}

	points := make([]*qdrant.PointStruct, 0, len(news))
	for index, item := range news {
		points = append(points, toPoint(item, vectors[index]))
	}
	_, err = i.Store.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: i.Collection,
		Wait:           qdrant.PtrOf(true),
		Points:         points,
	})
	return err
}

// embed returns one vector per news.
func (i Indexer) embed(
	ctx context.Context,
	news []*model.News,
) ([][]float32, error) {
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

	inputs := make([]string, 0, len(news))
	for _, item := range news {
		inputs = append(inputs, vectorsearch.DocumentPrompt+truncate.AtSentence(fullText(item), maxEmbeddedChars))
	}
	response, err := i.Embedder.Embed(ctx, &api.EmbedRequest{
		Model: vectorsearch.EmbeddingModel,
		Input: inputs,
	})
	if err != nil {
		tracing.Error(ctx, err)
		return nil, err
	}
	if len(response.Embeddings) != len(news) {
		return nil, fmt.Errorf("Ollama returned %d embeddings for %d news", len(response.Embeddings), len(news))
	}
	return response.Embeddings, nil
}

// ensureCollection creates the collection and its payload indexes if it is missing.
func (i Indexer) ensureCollection(
	ctx context.Context,
	denseSize int,
) error {
	exists, err := i.Store.CollectionExists(ctx, i.Collection)
	if err != nil || exists {
		return err
	}

	err = i.Store.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: i.Collection,
		VectorsConfig: qdrant.NewVectorsConfigMap(map[string]*qdrant.VectorParams{
			"dense": {
				Size:     uint64(denseSize),
				Distance: qdrant.Distance_Cosine,
			},
		}),
	})
	if err != nil {
		return err
	}
	return i.createPayloadIndexes(ctx)
}

func (i Indexer) createPayloadIndexes(ctx context.Context) error {
	indexes := []*qdrant.CreateFieldIndexCollection{
		{
			FieldName: "text",
			FieldType: qdrant.FieldType_FieldTypeText.Enum(),
			FieldIndexParams: qdrant.NewPayloadIndexParamsText(&qdrant.TextIndexParams{
				Tokenizer: qdrant.TokenizerType_Word,
				Scoring:   &qdrant.TextScoringParams{Type: qdrant.TextScoringType_Bm25},
			}),
		},
		{
			FieldName: "baseUrl",
			FieldType: qdrant.FieldType_FieldTypeKeyword.Enum(),
		},
		{
			FieldName: "host",
			FieldType: qdrant.FieldType_FieldTypeKeyword.Enum(),
		},
		{
			FieldName: "date",
			FieldType: qdrant.FieldType_FieldTypeDatetime.Enum(),
		},
	}
	for _, index := range indexes {
		index.CollectionName = i.Collection
		if _, err := i.Store.CreateFieldIndex(ctx, index); err != nil {
			return err
		}
	}
	return nil
}

// fullText is what the keyword (BM25) search looks at.
func fullText(news *model.News) string {
	return strings.Join(
		[]string{
			news.Title,
			news.Description,
			news.ContentRawText,
		},
		" ",
	)
}

// PointID is derived from the URL so re-indexing a document overwrites it.
func PointID(address string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(address)).String()
}

func toPoint(
	news *model.News,
	vector []float32,
) *qdrant.PointStruct {
	date := news.DatePublished
	if date == "" {
		date = time.Now().Format(time.RFC3339)
	}

	return &qdrant.PointStruct{
		Id: qdrant.NewIDUUID(PointID(news.URL)),
		Vectors: qdrant.NewVectorsMap(map[string]*qdrant.Vector{
			"dense": qdrant.NewVectorDense(vector),
		}),
		Payload: qdrant.NewValueMap(map[string]any{
			"title":    news.Title,
			"excerpt":  news.Description,
			"author":   news.Author,
			"language": news.Language,
			"url":      news.URL,
			"baseUrl":  baseURL(news.URL),
			"host":     host(news.URL),
			"content":  news.ContentRawText,
			"text":     fullText(news),
			"date":     date,
		}),
	}
}

// baseURL returns scheme and host, such as "https://github.com".
func baseURL(address string) string {
	parts := strings.Split(address, "/")
	return strings.Join(parts[:min(len(parts), 3)], "/")
}

func host(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Host
}
