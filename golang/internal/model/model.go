package model

import (
	"strings"

	"github.com/dlclark/regexp2"
)

type PayloadTypes interface {
	Article | Match | EnhancedMatch | Feed | News | Bookmark

	GetUrl() string
}

type Article struct {
	Url string `json:"url"`
}

func (a Article) GetUrl() string {
	return a.Url
}

type Feed struct {
	Url string `json:"url"`
}

func (f Feed) GetUrl() string {
	return f.Url
}

type Match struct {
	Keywords []Keyword `json:"keywords"`
	Url      string    `json:"url"`
	News     News      `json:"news"`
}

func (m Match) GetUrl() string {
	return m.Url
}

// EnhancedMatch is a Match with AI-generated additions; GetUrl comes from Match.
type EnhancedMatch struct {
	Match
	AI []AI `json:"ai"`
}

type AI struct {
	ModelIdentifier string `json:"model_identifier"`
	Analysis
}

// Analysis is the structured LLM response; the jsonschema tags constrain its output.
type Analysis struct {
	Verdict         string   `json:"verdict" jsonschema:"enum=Act,enum=Watch,enum=Skip"`
	Evidence        string   `json:"evidence" jsonschema:"enum=Vendor claim,enum=Author benchmark,enum=Independent study,enum=Peer-reviewed,enum=News report,enum=Opinion"`
	Headline        string   `json:"headline"`
	Summary         string   `json:"summary"`
	Takeaways       []string `json:"takeaways" jsonschema:"minItems=3,maxItems=3"`
	Assessment      string   `json:"assessment"`
	SuggestedPrompt string   `json:"suggested_prompt"`
}

// Answers with shorter summaries are filler, such as "Skip" or "the article could not be accessed".
const minSummaryWords = 30

func (a Analysis) TooShort() bool {
	return len(strings.Fields(a.Summary)) < minSummaryWords
}

type Bookmark struct {
	EnhancedMatch
	RaindropID int `json:"raindrop_id"`
}

func (b Bookmark) GetUrl() string {
	return b.Url
}

type Keyword struct {
	Regexp regexp2.Regexp `json:"-"`    // Don't serialize
	Text   string         `json:"Text"` // The original regex text
}
