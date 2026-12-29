// Package enhance adds AI-generated information to news, using Ollama.
package enhance

import (
	"cmp"
	"context"
	_ "embed" // for go:embed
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
	retryInterval = 5 * time.Second
	defaultModels = "qwen4:35b-a3b-dflash2-nvfp4,muse-glimmer:30b-mlx"
)

//go:embed prompt.txt
var systemPrompt string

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
