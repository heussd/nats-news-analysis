package model

import (
	"strings"
	"testing"
)

func TestAnalysisTooShort(t *testing.T) {
	for words, tooShort := range map[int]bool{0: true, 29: true, 30: false} {
		analysis := Analysis{Summary: strings.Repeat("word ", words)}
		if analysis.TooShort() != tooShort {
			t.Errorf("%d words: TooShort() = %v, want %v", words, !tooShort, tooShort)
		}
	}
}

func TestCompoundModel(t *testing.T) {
	em := EnhancedMatch{
		Match: Match{
			Keywords: []Keyword{},
			Url:      "http://example.com",
			News:     News{},
		},
		AI: []AI{
			{
				ModelIdentifier: "test-model",
				Analysis: Analysis{
					Summary: "test-summary",
				},
			},
		},
	}
	if em.GetUrl() != "http://example.com" {
		t.Errorf("Expected URL 'http://example.com', got '%s'", em.GetUrl())
	}
}
