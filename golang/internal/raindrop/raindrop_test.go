package raindrop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/stretchr/testify/assert"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestAddWithoutAnalysisSendsNoNote(t *testing.T) {
	var sent postPayload
	original := client.Transport
	client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		json.NewDecoder(r.Body).Decode(&sent)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"item":{"_id":7}}`)),
		}, nil
	})
	t.Cleanup(func() { client.Transport = original })
	match := model.EnhancedMatch{
		Match: model.Match{Url: "https://example.com/unanalysed"},
	}

	id, err := Add(context.Background(), &match)

	assert.NoError(t, err)
	assert.Equal(t, 7, id)
	assert.Equal(t, "https://example.com/unanalysed", sent.Link)
	assert.Empty(t, sent.Note)
}

func TestAdd(t *testing.T) {
	m := model.EnhancedMatch{
		Url: "https://www.tagesschau.de/wirtschaft/konjunktur/inflationsrate-juli-verbraucherpreise-100.html",
		Keywords: []model.Keyword{
			{
				Text: "(?i)^(?=.*(king|queen))(?=.*long).* as regex",
			},
			{
				Text: "(?i)(delicious).*(pie|recipes)",
			},
		},
		AI: []model.AI{
			{
				ModelIdentifier: "test-model",
				Analysis: model.Analysis{
					Verdict:         "Act",
					Evidence:        "Vendor claim",
					Headline:        "Test headline",
					Summary:         "Test summary",
					Takeaways:       []string{"Takeaway 1", "Takeaway 2", "Takeaway 3"},
					Assessment:      "Test assessment",
					SuggestedPrompt: "Test prompt",
				},
			},
		},
	}
	ret, err := Add(context.Background(), &m)
	assert.NoError(t, err)
	assert.NotZero(t, ret)
	print(ret)
}
