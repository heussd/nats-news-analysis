package keywords

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	cachedKeywords []model.Keyword
	cachedModTime  time.Time
	keywordsFile   = utils.GetEnv("KEYWORDS_FILE", "keywords.md")
)

func Match(s string) (matched []model.Keyword, err error) {
	var keywords []model.Keyword
	if keywords, err = CachedParsedKeywords(); err != nil {
		return nil, fmt.Errorf("cannot get keywords: %w", err)
	}

	for _, v := range keywords {
		if match, _ := v.Regexp.MatchString(s); match {
			matched = append(matched, v)
		}
	}
	return matched, nil
}

func CachedParsedKeywords() (keywords []model.Keyword, err error) {
	info, err := os.Stat(keywordsFile)
	if err != nil {
		return nil, fmt.Errorf("cannot stat keywords file: %w", err)
	}

	if info.ModTime().Equal(cachedModTime) {
		return cachedKeywords, nil
	}

	content, err := os.ReadFile(keywordsFile)
	if err != nil {
		return nil, fmt.Errorf("cannot read keywords file: %w", err)
	}

	keywords = []model.Keyword{}
	textLabel := "-"
	parserOn := false

	for _, line := range strings.Split(string(content), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		if strings.HasPrefix(strings.TrimSpace(line), "##") {
			textLabel = strings.TrimSpace(strings.TrimPrefix(line, "##"))
			slog.Info("Keyword section", "section", textLabel)
			continue
		}

		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.HasPrefix(line, "```") {
			parserOn = !parserOn
			continue
		}
		if !parserOn {
			continue
		}

		slog.Info("Parsing keyword as regex", "regex", line)

		regex := regexp2.MustCompile(line, 0)
		keywords = append(keywords, model.Keyword{
			Regexp: *regex,
			Text:   textLabel,
		})
	}
	cachedKeywords = keywords
	cachedModTime = info.ModTime()

	return cachedKeywords, nil
}
