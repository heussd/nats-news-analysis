package enhance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ollama/ollama/api"
)

func TestModelNames(t *testing.T) {
	names := modelNames(" first:1b, second:latest,,")
	expected := []string{
		"first:1b",
		"second:latest",
	}
	if !slices.Equal(names, expected) {
		t.Fatalf("got %q, want %q", names, expected)
	}
}

// fakeOllama answers one request after the other with the given summaries ("" is an error),
// and returns the "think" setting of every request it got.
func fakeOllama(
	t *testing.T,
	summaries ...string,
) *[]any {
	var thinking []any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Think any `json:"think"`
		}
		json.NewDecoder(r.Body).Decode(&request)
		summary := summaries[len(thinking)]
		thinking = append(thinking, request.Think)
		if summary == "" {
			http.Error(w, `{"error":"model failed"}`, http.StatusInternalServerError)
			return
		}
		analysis, _ := json.Marshal(map[string]string{"summary": summary})
		json.NewEncoder(w).Encode(map[string]any{"response": string(analysis), "done": true})
	}))
	address, _ := url.Parse(server.URL)
	original := client
	client = api.NewClient(address, server.Client())
	t.Cleanup(func() {
		client = original
		server.Close()
	})
	return &thinking
}

func TestAnalyseRetriesWithThinking(t *testing.T) {
	long := strings.Repeat("word ", 30)
	tests := map[string]struct {
		summaries []string
		thinking  []any
		fails     bool
	}{
		"first answer is good":  {summaries: []string{long}, thinking: []any{false}},
		"first answer is short": {summaries: []string{"Skip", long}, thinking: []any{false, "low"}},
		"first answer fails":    {summaries: []string{"", long}, thinking: []any{false, "low"}},
		"both are short":        {summaries: []string{"Skip", "Skip"}, thinking: []any{false, "low"}, fails: true},
		"second answer fails":   {summaries: []string{"Skip", ""}, thinking: []any{false, "low"}, fails: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			thinking := fakeOllama(t, test.summaries...)

			analysis, err := Analyse(context.Background(), "some-model", "Test text")

			if (err != nil) != test.fails {
				t.Fatalf("error %v, want failure: %v", err, test.fails)
			}
			if !test.fails && analysis.Summary != long {
				t.Fatalf("got summary %q", analysis.Summary)
			}
			if !slices.Equal(*thinking, test.thinking) {
				t.Fatalf("requests thought %v, want %v", *thinking, test.thinking)
			}
		})
	}
}
