package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/heussd/nats-news-analysis/internal/tracing"
)

const (
	defaultTop = 10
	maxTop     = 200
	// Bounds the work of one request: ranked search scores twice offset+top candidates.
	maxOffset      = 10_000
	requestTimeout = 30 * time.Second
)

type searchRequest struct {
	Query   string `json:"query"`
	Top     int    `json:"top"`
	Offset  int    `json:"offset"`
	BaseURL string `json:"baseUrl"`
	// Like is the URL of an indexed article to find related news for.
	Like string `json:"like"`
}

type searchResponse struct {
	Value []searchResult `json:"value"`
}

func (r searchRequest) validate() error {
	if r.Query == "" && r.Like == "" && r.BaseURL == "" {
		return errors.New("query must not be empty")
	}
	if r.Top < 1 || r.Top > maxTop {
		return fmt.Errorf("number of results must be between 1 and %d", maxTop)
	}
	if r.Offset < 0 || r.Offset > maxOffset {
		return fmt.Errorf("offset must be between 0 and %d", maxOffset)
	}
	return nil
}

func searchGet(search searcher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		request, err := parseParameters(r.URL.Query())
		respond(w, r, search, request, err)
	}
}

func searchPost(search searcher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		request, err := parseBody(r.Body)
		respond(w, r, search, request, err)
	}
}

func parseParameters(parameters url.Values) (searchRequest, error) {
	request := searchRequest{
		Query:   parameters.Get("q"),
		BaseURL: parameters.Get("u"),
		Like:    parameters.Get("like"),
	}
	var topError, offsetError error
	request.Top, topError = intParameter(parameters, "n", defaultTop)
	request.Offset, offsetError = intParameter(parameters, "offset", 0)
	return request, errors.Join(topError, offsetError)
}

func intParameter(
	parameters url.Values,
	name string,
	fallback int,
) (int, error) {
	if !parameters.Has(name) {
		return fallback, nil
	}
	value, err := strconv.Atoi(parameters.Get(name))
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	return value, nil
}

func parseBody(body io.Reader) (searchRequest, error) {
	request := searchRequest{Top: defaultTop}
	data, err := io.ReadAll(body)
	if err != nil {
		return request, err
	}
	return request, json.Unmarshal(data, &request)
}

func respond(
	w http.ResponseWriter,
	r *http.Request,
	search searcher,
	request searchRequest,
	parseError error,
) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	if err := errors.Join(parseError, request.validate()); err != nil {
		writeError(ctx, w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	start := time.Now()
	results, err := search.find(ctx, request)
	if err != nil {
		fail(ctx, w, err)
		return
	}

	slog.InfoContext(
		ctx,
		"Search",
		"query", request.Query,
		"base-url", request.BaseURL,
		"like", request.Like,
		"offset", request.Offset,
		"results", len(results),
		"duration-ms", time.Since(start).Milliseconds(),
	)
	writeJSON(ctx, w, http.StatusOK, searchResponse{Value: results})
}

func fail(
	ctx context.Context,
	w http.ResponseWriter,
	err error,
) {
	if errors.Is(err, errNotIndexed) {
		slog.InfoContext(ctx, "No related news", "error", err)
		writeError(ctx, w, http.StatusNotFound, err.Error())
		return
	}
	tracing.Error(ctx, err)
	slog.ErrorContext(ctx, "Search failed", "error", err)

	var backend backendError
	if errors.As(err, &backend) {
		writeError(ctx, w, http.StatusBadGateway, "Search backend error: "+err.Error())
		return
	}
	writeError(ctx, w, http.StatusInternalServerError, "Internal Server Error")
}

func writeError(
	ctx context.Context,
	w http.ResponseWriter,
	status int,
	detail string,
) {
	writeJSON(ctx, w, status, map[string]string{"detail": detail})
}

func writeJSON(
	ctx context.Context,
	w http.ResponseWriter,
	status int,
	body any,
) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.ErrorContext(ctx, "Failed to send response", "error", err)
	}
}
