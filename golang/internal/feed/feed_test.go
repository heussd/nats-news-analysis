package feed

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SlyMarbo/rss"
	"github.com/stretchr/testify/assert"
)

func fetchNoErr(t *testing.T, url string) []string {
	res, err := FetchFeedAndExtractArticleUrls(context.Background(), url)
	assert.NoError(t, err)
	return res
}

func TestLocalIT(t *testing.T) {
	assert.True(t, len(fetchNoErr(t, "https://www.tagesschau.de/xml/rss2/")) > 0)
	assert.True(t, len(fetchNoErr(t, "https://www.heise.de/rss/heise-atom.xml")) > 0)
	assert.True(t, len(fetchNoErr(t, "https://neverworkintheory.org/atom.xml")) > 0)
}

func TestTechMeme(t *testing.T) {
	res, err := FetchFeedAndExtractArticleUrls(context.Background(), "https://www.techmeme.com/feed.xml")
	assert.NoError(t, err)
	assert.Nil(t, err)
	assert.True(t, len(res) > 0)

	first := res[0]
	assert.NotEmpty(t, first)
	assert.NotContains(t, first, "https://www.techmeme.com")
}

func TestLinksSurroundedByLineBreaks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		_, _ = io.WriteString(w, `<rss version="2.0"><channel><title>Feed</title>
			<item><title>Absolute</title><guid>1</guid><link>
https://example.com/absolute
</link></item>
			<item><title>Relative</title><guid>2</guid><link>
relative
</link></item>
		</channel></rss>`)
	}))
	defer server.Close()

	expected := []string{
		"https://example.com/absolute",
		server.URL + "/relative",
	}
	assert.Equal(t, expected, fetchNoErr(t, server.URL))
}

func TestError(t *testing.T) {
	_, err := FetchFeedAndExtractArticleUrls(context.Background(), "hello world")
	assert.Error(t, err)
}

func TestBaseUrl(t *testing.T) {
	assert.Equal(t, "https://www.example.com", getBaseUrl("https://www.example.com/feed.xml"))
	assert.Equal(t, "https://user:pass@localhost:8080", getBaseUrl("https://user:pass@localhost:8080/user/1000/profile?p=n#abc"))
}

func TestTechmemeArticleLinkHelper(t *testing.T) {
	item := &rss.Item{
		Summary: `<a href="https://example.com/123">Article</a><a href="https://example.com/456">Article 2</a>`,
	}
	link := techmemeArticleLinkHelper(item)
	assert.Equal(t, "https://example.com/123", link)
}

func TestFilter(t *testing.T) {
	testTitles := map[string]bool{
		"PARTNER CONTENT:":    true,
		"SPONSORED:":          true,
		"SPONSORED ":          false,
		"NOT SPONSORED":       false,
		"Just a random title": false,
	}

	for title, expected := range testTitles {
		item := &rss.Item{Title: title}
		assert.Equal(t, expected, filteredOut(item), title)
	}
}
