// Package enhance adds AI-generated information to news, using Ollama.
package enhance

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/invopop/jsonschema"
	"github.com/ollama/ollama/api"
	"github.com/ollama/ollama/envconfig"
)

const (
	systemPrompt = `
The user message is an article: its title, then its text. Analyse it
for an IT expert, developer and leader at a large professional services
firm. Use only facts and numbers from the article. Format text fields
as Markdown.

- verdict: Act (do, check or decide something now), Watch (relevant,
no action yet) or Skip (low relevance).
- evidence, the strongest the article offers: Vendor claim, Author
benchmark (tested their own product or method), Independent study,
Peer-reviewed, News report or Opinion.
- headline: at most 15 words, a claim: what happened and why it matters.
- summary: 3 to 5 sentences, the most important or surprising points,
nothing obvious. If the article has figures, put ** around the one that
carries the story.
- takeaways: three sentences of at most 10 words each, plain words,
understandable without the rest: (1) who did what, (2) why it matters,
(3) what to do, avoid or change. Name the subject, not "it" or "this".
Only takeaway 1 may contain a figure, bold, saying what it measures;
takeaways 2 and 3 contain no figures.
- assessment: at most 25 words, as a sceptical senior IT leader. Don't
summarise. Name the weakest claim, data or incentive, then what it
means in practice. Take a clear position.
- suggested_prompt (empty for Skip): at most 30 words, an instruction to
an AI coding assistant that applies the article to my own environment.
Name the concrete setting, tool or check. No placeholders.
`
	retryInterval = 5 * time.Second
	defaultModels = "qwen4:35b-a3b-dflash2-nvfp4,muse-glimmer:30b-mlx"
)

// Models each analyse every match; the first one's analysis is shown by default.
// An empty OLLAMA_MODELS, as passed on by compose if unset, selects the default.
var Models = modelNames(cmp.Or(utils.GetEnv("OLLAMA_MODELS", ""), defaultModels))

var analysisSchema = mustMarshal(
	(&jsonschema.Reflector{
		DoNotReference: true,
	}).Reflect(&model.Analysis{}),
)

// The server address is read from OLLAMA_HOST.
var client = api.NewClient(
	envconfig.Host(),
	&http.Client{Transport: tracing.Transport(nil, "ollama")},
)

func modelNames(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
}

// WaitForModels blocks until Ollama is reachable and has all Models, or ctx is cancelled.
func WaitForModels(ctx context.Context) error {
	for _, name := range Models {
		if err := waitForModel(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

func waitForModel(
	ctx context.Context,
	name string,
) error {
	for {
		_, err := client.Show(ctx, &api.ShowRequest{Model: name})
		if err == nil {
			return nil
		}
		slog.InfoContext(ctx, "Waiting for Ollama model", "model", name, "error", err)

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryInterval):
		}
	}
}

var errTooShort = errors.New("analysis too short")

// Analyse asks a second time if the first answer fails or is too short.
func Analyse(
	ctx context.Context,
	name string,
	text string,
) (model.Analysis, error) {
	analysis, err := generate(ctx, name, text)
	if err == nil && !analysis.TooShort() {
		return analysis, nil
	}
	slog.WarnContext(
		ctx,
		"Trying again",
		"model", name,
		"error", cmp.Or(err, errTooShort),
	)

	analysis, err = generate(ctx, name, text)
	if err != nil {
		return model.Analysis{}, err
	}
	if analysis.TooShort() {
		return model.Analysis{}, errTooShort
	}
	return analysis, nil
}

func generate(
	ctx context.Context,
	name string,
	text string,
) (model.Analysis, error) {
	stream := false
	request := &api.GenerateRequest{
		Model:  name,
		System: systemPrompt,
		Prompt: text,
		Stream: &stream,
		// Muse Glimmer in Ollama is slower with thinking off: it seems to think anyway, hidden and longer.
		Think:  &api.ThinkValue{Value: "low"},
		Format: analysisSchema,
	}

	var analysis model.Analysis
	err := client.Generate(ctx, request, func(response api.GenerateResponse) error {
		return json.Unmarshal([]byte(response.Response), &analysis)
	})
	if err != nil {
		return model.Analysis{}, fmt.Errorf("cannot generate analysis: %w", err)
	}

	return analysis, nil
}

func mustMarshal(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}
