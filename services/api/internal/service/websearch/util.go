package websearchsvc

// Two small helpers the tools share, both about the boundary between a page and
// a model's context.

import (
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

// normalizePageURL is the knowledge base's own link rule, reused rather than
// restated: absolute http(s), lower-case host, no fragment. An agent that pastes
// "https://example.com/pricing#annual" and one that pastes the same page without
// the anchor must get one page, not two.
func normalizePageURL(raw string) (string, error) {
	return webfetch.NormalizeURL(raw)
}

// clipRunes cuts text to n runes and reports that it did.
//
// Rune-based, not byte-based: a page in Russian, Japanese or any Cyrillic script
// has multi-byte letters, and a byte cut lands inside one of them, producing the
// replacement character as the last thing a model reads.
//
// The cut is silent rather than marked with an ellipsis because the response
// carries a `truncated` flag, which is what a caller branches on.
func clipRunes(text string, n int) (string, bool) {
	count := 0
	for i := range text {
		if count == n {
			return text[:i], true
		}
		count++
	}
	return text, false
}
