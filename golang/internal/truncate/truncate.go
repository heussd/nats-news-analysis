package truncate

import "unicode"

// AtSentence cuts text at the end of the first sentence that ends after limit characters.
func AtSentence(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	for i := limit; i < len(runes); i++ {
		switch runes[i] {
		case '.', '!', '?', '…', '‽':
			if i+1 == len(runes) || unicode.IsSpace(runes[i+1]) {
				return string(runes[:i+1])
			}
		// CJK text has no spaces between sentences.
		case '。', '！', '？', '｡':
			return string(runes[:i+1])
		}
	}
	return text
}
