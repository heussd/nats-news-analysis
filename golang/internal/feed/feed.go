package feed

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/SlyMarbo/rss"
	"github.com/heussd/nats-news-analysis/internal/tracing"
)

// https://stackoverflow.com//questions/72387330/how-to-extract-base-url-using-golang#answer-72387843
func getBaseUrl(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""

	return u.String()
}

var client = &http.Client{
	Timeout:   time.Second * 60,
	Transport: tracing.Transport(nil, "rss-feed"),
}

// fetchFunc returns an rss fetch function whose requests belong to ctx's trace.
func fetchFunc(ctx context.Context) rss.FetchFunc {
	return func(url string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		return client.Do(req)
	}
}

func FetchFeedAndExtractArticleUrls(ctx context.Context, feedUrl string) (articleUrls []string, err error) {
	var feed *rss.Feed
	if feed, err = rss.FetchByFunc(fetchFunc(ctx), feedUrl); err != nil {
		return articleUrls, fmt.Errorf("failed to fetch %s: %w", feedUrl, err)
	}

	// Force feed update
	feed.Refresh = time.Now()

	if err = feed.Update(); err != nil {
		return articleUrls, fmt.Errorf("feed %s not updated: %w", feedUrl, err)
	}

	for _, item := range feed.Items {
		// Some feeds put line breaks around their links
		link := strings.TrimSpace(item.Link)

		if filteredOut(item) {
			continue
		}

		// Some feeds only serve relative article urls
		if !strings.HasPrefix(link, "http") {
			link = getBaseUrl(feedUrl) + "/" + link
		}

		if strings.HasPrefix(link, "https://www.techmeme.com") {
			link = techmemeArticleLinkHelper(item)
		}

		articleUrls = append(articleUrls, link)
	}

	if len(articleUrls) == 0 {
		return articleUrls, fmt.Errorf("no articles found in feed %s", feedUrl)
	}

	return articleUrls, nil
}

var firstHrefRegex = regexp.MustCompile(`(?i)href="(https?://[^"]+)"`)

func techmemeArticleLinkHelper(item *rss.Item) string {
	if m := firstHrefRegex.FindStringSubmatch(item.Summary); m != nil {
		return m[1]
	}
	return ""
}

var filteredTitles = []string{
	"PARTNER CONTENT:",
	"SPONSORED:",
}

func filteredOut(item *rss.Item) bool {
	for _, filteredTitle := range filteredTitles {
		if strings.HasPrefix(item.Title, filteredTitle) {
			return true
		}
	}
	return false
}
