package raindrop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	RaindropCollection      = utils.GetEnv("RAINDROP_COLLECTION", "")
	RaindropCollectionId, _ = strconv.Atoi(RaindropCollection)
	// Not utils.GetEnv, which logs the value
	RaindropAccessToken = os.Getenv("RAINDROP_ACCESS_TOKEN")
)

func init() {
	utils.RequireNotEmpty(RaindropCollection, "RAINDROP_COLLECTION")
	utils.RequireNotEmpty(RaindropAccessToken, "RAINDROP_ACCESS_TOKEN")
}

var client = &http.Client{Transport: tracing.Transport(nil, "raindrop")}

type postResponse struct {
	Item struct {
		Id int `json:"_id"`
	} `json:"item"`
}

func Add(ctx context.Context, match *model.EnhancedMatch) (raindropID int, err error) {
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
		Note: noteFor(match.AI),
	}

	var jsonBytes []byte
	if jsonBytes, err = json.Marshal(payload); err != nil {
		return 0, fmt.Errorf("cannot marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		"POST",
		"https://api.raindrop.io/rest/v1/raindrop?",
		bytes.NewBuffer(jsonBytes))
	if err != nil {
		return 0, fmt.Errorf("cannot create request: %w", err)
	}

	req.Header.Add("Content-Type", "application/json")
	req.Header.Add("Authorization", "Bearer "+RaindropAccessToken)

	var res *http.Response
	if res, err = client.Do(req); err != nil {
		return 0, fmt.Errorf("error doing request: %w", err)
	}

	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("error response from raindrop: %s", res.Status)
	}

	var response postResponse
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		return 0, fmt.Errorf("cannot decode raindrop response: %w", err)
	}

	if response.Item.Id == 0 {
		return 0, fmt.Errorf("raindrop response does not contain an ID")
	}

	return response.Item.Id, nil
}

// noteFor shows the first model's analysis; without any, the bookmark gets no note.
func noteFor(analyses []model.AI) string {
	if len(analyses) == 0 {
		return ""
	}
	return note(analyses[0].Analysis)
}

func note(analysis model.Analysis) string {
	var builder strings.Builder
	fmt.Fprintf(
		&builder,
		"**%s** · %s\n",
		analysis.Verdict,
		analysis.Evidence,
	)
	fmt.Fprintf(
		&builder,
		"## %s\n%s\n\n",
		analysis.Headline,
		analysis.Summary,
	)
	for _, takeaway := range analysis.Takeaways {
		fmt.Fprintf(&builder, "- %s\n", takeaway)
	}
	fmt.Fprintf(&builder, "\n**Assessment:** %s\n", analysis.Assessment)
	if analysis.SuggestedPrompt != "" {
		fmt.Fprintf(&builder, "**Suggested prompt:**\n```\n%s\n```\n", analysis.SuggestedPrompt)
	}
	return builder.String()
}
