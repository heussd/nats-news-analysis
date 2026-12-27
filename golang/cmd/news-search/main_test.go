package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heussd/nats-news-analysis/internal/newsindex"
	"github.com/heussd/nats-news-analysis/internal/vectorsearch"
	"github.com/ollama/ollama/api"
	"github.com/qdrant/go-client/qdrant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeStore struct {
	points  []*qdrant.ScoredPoint
	failure error
	request *qdrant.QueryPoints
}

func (s *fakeStore) Query(
	ctx context.Context,
	request *qdrant.QueryPoints,
) ([]*qdrant.ScoredPoint, error) {
	s.request = request
	return s.points, s.failure
}

type fakeEmbedder struct {
	failure error
	input   any
}

func (e *fakeEmbedder) Embed(
	ctx context.Context,
	request *api.EmbedRequest,
) (*api.EmbedResponse, error) {
	e.input = request.Input
	return &api.EmbedResponse{Embeddings: [][]float32{{1, 0, 0}}}, e.failure
}

func call(
	store *fakeStore,
	embedder *fakeEmbedder,
	method string,
	target string,
	body string,
) *httptest.ResponseRecorder {
	handler := routes(searcher{
		store:      store,
		embedder:   embedder,
		collection: "news",
	})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, strings.NewReader(body)))
	return recorder
}

func TestSearchReturnsPayloadWithScoreAndNulls(t *testing.T) {
	store := &fakeStore{
		points: []*qdrant.ScoredPoint{{
			Score: 0.5,
			Payload: qdrant.NewValueMap(map[string]any{
				"title": "Gopher news",
				"url":   "https://example.com/a",
				"date":  nil,
			}),
		}},
	}
	embedder := &fakeEmbedder{}

	response := call(store, embedder, "GET", "/search?q=gopher", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"value": [{
		"title": "Gopher news",
		"excerpt": "",
		"author": "",
		"language": "",
		"url": "https://example.com/a",
		"content": "",
		"date": null,
		"baseUrl": null,
		"host": null,
		"@search.score": 0.5
	}]}`, response.Body.String())
	assert.Equal(t, vectorsearch.QueryPrompt+"gopher", embedder.input)
	assert.Equal(t, uint64(10), store.request.GetLimit())
	assert.Equal(t, uint64(20), store.request.GetPrefetch()[0].GetLimit())
}

func TestLaterPageSkipsAndScoresDeeper(t *testing.T) {
	store := &fakeStore{}

	response := call(store, &fakeEmbedder{}, "POST", "/search", `{"query": "q", "top": 5, "offset": 15}`)

	require.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"value": []}`, response.Body.String())
	assert.Equal(t, uint64(15), store.request.GetOffset())
	assert.Equal(t, uint64(5), store.request.GetLimit())
	for _, prefetch := range store.request.GetPrefetch() {
		assert.Equal(t, uint64(40), prefetch.GetLimit())
	}
}

func TestBaseURLReturnsNewestWithoutEmbedding(t *testing.T) {
	store := &fakeStore{}
	embedder := &fakeEmbedder{}

	response := call(store, embedder, "GET", "/search?u=github.com&n=3&offset=6", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.Nil(t, embedder.input)
	assert.Equal(t, "date", store.request.GetQuery().GetOrderBy().GetKey())
	assert.Equal(t, qdrant.Direction_Desc, store.request.GetQuery().GetOrderBy().GetDirection())
	assert.Len(t, store.request.GetFilter().GetShould(), 2)
	assert.Equal(t, uint64(6), store.request.GetOffset())
}

func TestSiteNarrowsEveryPrefetchOfQuerySearch(t *testing.T) {
	store := &fakeStore{}
	embedder := &fakeEmbedder{}

	response := call(store, embedder, "GET", "/search?q=gopher&u=github.com", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, vectorsearch.QueryPrompt+"gopher", embedder.input)
	require.Len(t, store.request.GetPrefetch(), 2)
	for _, prefetch := range store.request.GetPrefetch() {
		assert.Len(t, prefetch.GetFilter().GetShould(), 2)
	}
}

func TestSiteNarrowsRelatedNews(t *testing.T) {
	store := &fakeStore{}

	response := call(store, &fakeEmbedder{}, "GET", "/search?like=https://example.com/a&u=github.com", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.Len(t, store.request.GetFilter().GetShould(), 2)
}

func TestLikeQueriesByPointIDWithoutEmbedding(t *testing.T) {
	address := "https://example.com/a?x=1&y=2#z"
	cases := map[string][3]string{
		"GET":  {"GET", "/search?like=https%3A%2F%2Fexample.com%2Fa%3Fx%3D1%26y%3D2%23z", ""},
		"POST": {"POST", "/search", `{"like": "https://example.com/a?x=1&y=2#z"}`},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{}
			embedder := &fakeEmbedder{}

			response := call(store, embedder, input[0], input[1], input[2])

			require.Equal(t, http.StatusOK, response.Code)
			assert.Nil(t, embedder.input)
			id := store.request.GetQuery().GetNearest().GetId()
			assert.Equal(t, newsindex.PointID(address), id.GetUuid())
			assert.Equal(t, "dense", store.request.GetUsing())
		})
	}
}

func TestLikeUnindexedArticleIsNotFound(t *testing.T) {
	store := &fakeStore{failure: status.Error(codes.NotFound, "No point with id")}

	response := call(store, &fakeEmbedder{}, "GET", "/search?like=https://example.com/a", "")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, `{"detail": "article is not indexed"}`, response.Body.String())
}

func TestInvalidInputIsUnprocessable(t *testing.T) {
	cases := map[string][2]string{
		"missing query":     {"/search", ""},
		"zero results":      {"/search?q=x&n=0", ""},
		"too many results":  {"/search?q=x&n=201", ""},
		"not a number":      {"/search?q=x&n=ten", ""},
		"empty number":      {"/search?q=x&n=", ""},
		"negative offset":   {"/search?q=x&offset=-1", ""},
		"huge offset":       {"/search?q=x&offset=10001", ""},
		"empty body":        {"/search", ""},
		"explicit zero top": {"/search", `{"query": "x", "top": 0}`},
		"broken JSON":       {"/search", `{"query": "x"`},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			method := "GET"
			if input[1] != "" || name == "empty body" {
				method = "POST"
			}
			store := &fakeStore{}

			response := call(store, &fakeEmbedder{}, method, input[0], input[1])

			assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
			assert.Nil(t, store.request)
		})
	}
}

func TestQdrantFailureIsBadGateway(t *testing.T) {
	store := &fakeStore{failure: errors.New("qdrant is down")}

	response := call(store, &fakeEmbedder{}, "GET", "/search?q=x", "")

	assert.Equal(t, http.StatusBadGateway, response.Code)
}

func TestEmbeddingFailureIsInternalError(t *testing.T) {
	embedder := &fakeEmbedder{failure: errors.New("ollama is down")}

	response := call(&fakeStore{}, embedder, "GET", "/search?q=x", "")

	assert.Equal(t, http.StatusInternalServerError, response.Code)
}
