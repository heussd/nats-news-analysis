package newsindex

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/vectorsearch"
	"github.com/ollama/ollama/api"
	"github.com/qdrant/go-client/qdrant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStore struct {
	exists  bool
	failure error
	indexes []string
	upserts []*qdrant.UpsertPoints
}

func (s *fakeStore) CollectionExists(
	ctx context.Context,
	collection string,
) (bool, error) {
	return s.exists, nil
}

func (s *fakeStore) CreateCollection(
	ctx context.Context,
	request *qdrant.CreateCollection,
) error {
	s.exists = true
	return nil
}

func (s *fakeStore) CreateFieldIndex(
	ctx context.Context,
	request *qdrant.CreateFieldIndexCollection,
) (*qdrant.UpdateResult, error) {
	s.indexes = append(s.indexes, request.FieldName)
	return nil, nil
}

func (s *fakeStore) Upsert(
	ctx context.Context,
	request *qdrant.UpsertPoints,
) (*qdrant.UpdateResult, error) {
	s.upserts = append(s.upserts, request)
	return nil, s.failure
}

type fakeEmbedder struct {
	inputs []string
}

func (e *fakeEmbedder) Embed(
	ctx context.Context,
	request *api.EmbedRequest,
) (*api.EmbedResponse, error) {
	e.inputs = request.Input.([]string)
	return &api.EmbedResponse{Embeddings: make([][]float32, len(e.inputs))}, nil
}

func index(
	store *fakeStore,
	embedder *fakeEmbedder,
	news ...*model.News,
) error {
	return Indexer{
		Store:      store,
		Embedder:   embedder,
		Collection: "news",
	}.Index(context.Background(), news)
}

func TestIndexesBatchInOneUpsert(t *testing.T) {
	store := &fakeStore{}
	embedder := &fakeEmbedder{}

	err := index(
		store,
		embedder,
		&model.News{
			URL:           "https://github.com/lone-lang/lone",
			Title:         "A",
			Description:   "Short",
			DatePublished: "2026-09-01T00:00:00Z",
		},
		&model.News{Title: "skipped without url"},
		&model.News{URL: "https://news.example/b"},
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"text", "baseUrl", "host", "date"}, store.indexes)
	require.Len(t, store.upserts, 1)
	require.Len(t, store.upserts[0].Points, 2)
	first := store.upserts[0].Points[0]
	// A point stored by the former indexer: re-indexing must overwrite it.
	assert.Equal(t, "01ad90b4-89f3-54ef-92ad-e2fa5fed5644", first.Id.GetUuid())
	assert.Equal(t, "Short", first.Payload["excerpt"].GetStringValue())
	assert.Equal(t, "https://github.com", first.Payload["baseUrl"].GetStringValue())
	assert.Equal(t, "github.com", first.Payload["host"].GetStringValue())
	assert.Equal(t, "2026-09-01T00:00:00Z", first.Payload["date"].GetStringValue())
	assert.NotEmpty(t, store.upserts[0].Points[1].Payload["date"].GetStringValue())
}

func TestEmbedsOnlyTheStartOfLongNewsButStoresAll(t *testing.T) {
	store := &fakeStore{exists: true}
	embedder := &fakeEmbedder{}
	content := strings.Repeat("A sentence. ", 2000)

	err := index(store, embedder, &model.News{
		URL:            "https://news.example/long",
		ContentRawText: content,
	})

	require.NoError(t, err)
	embedded := strings.TrimPrefix(embedder.inputs[0], vectorsearch.DocumentPrompt)
	assert.InDelta(t, maxEmbeddedChars, len(embedded), 20)
	assert.True(t, strings.HasSuffix(embedded, "sentence."))
	assert.Equal(t, content, store.upserts[0].Points[0].Payload["content"].GetStringValue())
}

func TestReportsStoreFailure(t *testing.T) {
	store := &fakeStore{
		exists:  true,
		failure: errors.New("qdrant is down"),
	}

	err := index(store, &fakeEmbedder{}, &model.News{URL: "https://news.example/a"})

	assert.ErrorIs(t, err, store.failure)
}
