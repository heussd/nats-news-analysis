package raindrop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	RaindropCollection      = utils.GetEnv("RAINDROP_COLLECTION", "")
	RaindropCollectionId, _ = strconv.Atoi(RaindropCollection)
	RaindropAccessToken     = utils.GetEnv("RAINDROP_ACCESS_TOKEN", "")
)

func init() {
	utils.RequireNotEmpty(RaindropCollection, "RAINDROP_COLLECTION")
	utils.RequireNotEmpty(RaindropAccessToken, "RAINDROP_ACCESS_TOKEN")
}

var client = &http.Client{Transport: tracing.Transport(nil, "raindrop")}

func Add(ctx context.Context, match *model.Match) (err error) {
	var keywords []string
	for _, v := range match.Keywords {
		keywords = append(keywords, v.Text)
	}

	payload := postPayload{
		PleaseParse: pleaseParse{},
		Collection: collection{
			Id: RaindropCollectionId,
		},
		Link: match.Url,
		Tags: keywords,
	}

	var jsonBytes []byte
	if jsonBytes, err = json.Marshal(payload); err != nil {
		return fmt.Errorf("cannot unmarshall: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		"POST",
		"https://api.raindrop.io/rest/v1/raindrop?=",
		bytes.NewBuffer(jsonBytes))
	if err != nil {
		return fmt.Errorf("cannot create request: %w", err)
	}

	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Authorization", "Bearer "+RaindropAccessToken)

	var res *http.Response
	if res, err = client.Do(req); err != nil {
		return fmt.Errorf("error doing request: %w", err)
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("error response from raindrop: %s", res.Status)
	}

	return nil
}
