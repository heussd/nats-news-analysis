// Package vectorsearch holds what news-indexer and news-search must agree on.
package vectorsearch

import (
	"errors"
	"net/url"
	"strconv"

	"github.com/qdrant/go-client/qdrant"
)

// Ollama does not apply the model's prompts; these are the "Document" and "SearchQuery"
// prompts from google/embeddinggemma-2's config_sentence_transformers.json.
const (
	EmbeddingModel = "embeddinggemma-2:270m"
	DocumentPrompt = "title: none | text: "
	QueryPrompt    = "task: search result | query: "
)

const (
	DefaultServer   = "http://localhost:6334"
	defaultGRPCPort = 6334
)

// Config reads a server address such as "http://qdrant:6334" (the gRPC port).
func Config(server string) (*qdrant.Config, error) {
	address, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	if address.Hostname() == "" {
		return nil, errors.New("QDRANT_SERVER must be a URL such as " + DefaultServer)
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
