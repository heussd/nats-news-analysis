package keywords

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/stretchr/testify/assert"
)

func hasMatch(matched []model.Keyword, err error) bool {
	return len(matched) > 0 && err == nil
}

func TestParser(t *testing.T) {
	kw, err := CachedParsedKeywords()
	assert.NoError(t, err)

	assert.Equal(t, len(kw), 9)

	assert.NotEmpty(t, kw)
	assert.Equal(t, kw[0].Text, "Food")
	assert.Equal(t, kw[0].Regexp.String(), "(?i)\\b(Apple|peach)")

	assert.Equal(t, kw[1].Text, "Food")
	assert.Equal(t, kw[1].Regexp.String(), "(?i)banana Split")
}

func TestReloadsOnlyWhenFileIsModified(t *testing.T) {
	originalFile := keywordsFile
	t.Cleanup(func() {
		keywordsFile = originalFile
		cachedModTime = time.Time{}
	})
	keywordsFile = filepath.Join(t.TempDir(), "keywords.md")
	firstModTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	write := func(keyword string, modTime time.Time) {
		content := "```\n" + keyword + "\n```\n"
		assert.NoError(t, os.WriteFile(keywordsFile, []byte(content), 0o600))
		assert.NoError(t, os.Chtimes(keywordsFile, modTime, modTime))
	}

	write("first", firstModTime)
	assert.True(t, hasMatch(Match("first")))

	write("second", firstModTime)
	assert.True(t, hasMatch(Match("first")))

	write("second", firstModTime.Add(time.Second))
	assert.True(t, hasMatch(Match("second")))
	assert.False(t, hasMatch(Match("first")))
}

func TestLocalIT(t *testing.T) {
	assert.Equal(t, true, hasMatch(Match("Peach")))
	assert.Equal(t, false, hasMatch(Match("Pineapple")))
	assert.Equal(t, false, hasMatch(Match("Hamburger")))
	assert.Equal(t, true, hasMatch(Match("Apple")))
	assert.Equal(t, true, hasMatch(Match("Banana split")))
	assert.Equal(t, true, hasMatch(Match("Delicious pineapple recipes")))
	assert.Equal(t, true, hasMatch(Match("Delicious recipes")))
	assert.Equal(t, true, hasMatch(Match("Delicious pineapple pies")))
	assert.Equal(t, true, hasMatch(Match("Delicious dark-chocolate pineapple pies")))
	assert.Equal(t, true, hasMatch(Match("ICE cold cream")))
	assert.Equal(t, false, hasMatch(Match("ICE and also some cream")))
	assert.Equal(t, false, hasMatch(Match("whipped cream")))
	assert.Equal(t, false, hasMatch(Match("# Should not match")))

	assert.Equal(t, false, hasMatch(Match("Mister Cool")))
	assert.Equal(t, false, hasMatch(Match("Miss Gray")))
	assert.Equal(t, true, hasMatch(Match("Mississippi")))

	assert.Equal(t, false, hasMatch(Match("Bias")))
	assert.Equal(t, true, hasMatch(Match("as")))

	assert.Equal(t, true, hasMatch(Match("All of us")))
	assert.Equal(t, true, hasMatch(Match("All-of-us")))
	assert.Equal(t, false, hasMatch(Match("Alloofuus")))

	assert.Equal(t, false, hasMatch(Match("I drink cold beer. I eat hot pizza.")))
	assert.Equal(t, true, hasMatch(Match("I ate cold yummy pizza yesterday afternoon. I drink hot chocolate.")))

	assert.Equal(t, true, hasMatch(Match("The king lived long and prosper.")))
	assert.Equal(t, true, hasMatch(Match("Long live the king.")))
	assert.Equal(t, true, hasMatch(Match("The queen lived long and prosper.")))
	assert.Equal(t, true, hasMatch(Match("Long live the queen.")))

	assert.Equal(t, false, hasMatch(Match("Like king and queen.")))
}
