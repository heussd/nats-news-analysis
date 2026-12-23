package htmlsanitise

import (
	"html"
	"strings"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/microcosm-cc/bluemonday"
)

func ExtractFields(news *model.News) string {
	text := strings.Join([]string{
		news.Title,
		news.Description,
		news.Content,
	}, " ")

	return text
}

// Sanitize returns the plain text of an HTML fragment, without its code blocks. Some sites wrap
// the whole article in them: if next to nothing is left without, the code blocks are the article.
func Sanitize(text string) string {
	withCode := plainText(bluemonday.StrictPolicy(), text)
	withoutCode := plainText(bluemonday.StrictPolicy().SkipElementsContent("pre", "code"), text)

	if len(withoutCode) < len(withCode)/10 {
		return withCode
	}
	return withoutCode
}

func plainText(
	policy *bluemonday.Policy,
	text string,
) string {
	text = policy.
		AddSpaceWhenStrippingTag(true).
		Sanitize(text)

	text = html.UnescapeString(text)
	text = strings.Join(strings.Fields(text), " ")
	text = strings.TrimSpace(text)

	return text
}
