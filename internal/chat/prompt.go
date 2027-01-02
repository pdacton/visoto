package chat

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pdacton/visoto/internal/sparql"
)

// The answer post-processing every adapter shares.

// convertHTMLLinksToMarkdown converts HTML anchor tags to markdown format.
func convertHTMLLinksToMarkdown(text string) string {
	htmlLinkPattern := regexp.MustCompile(`<a\s+href="([^"]+)">([^<]+)</a>`)
	return htmlLinkPattern.ReplaceAllString(text, "[$2]($1)")
}

// transformIRIsToLinks converts bare URIs and markdown links to Visoto resource links.
func transformIRIsToLinks(text string) string {
	// Handle URIs already in markdown format: [text](https://...)
	markdownPattern := regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)]+)\)`)
	result := markdownPattern.ReplaceAllStringFunc(text, func(match string) string {
		submatches := markdownPattern.FindStringSubmatch(match)
		if len(submatches) == 3 {
			label := submatches[1]
			uri := submatches[2]
			return fmt.Sprintf("[%s](%s)", label, sparql.ResourceHref(uri))
		}
		return match
	})

	// Handle bare URIs not inside markdown links. Punctuation that ends the
	// URI belongs to the sentence ("… see https://ex.test/a."), not the link.
	bareUriPattern := regexp.MustCompile(`(^|\s)(https?://[^\s)\]]+)`)
	result = bareUriPattern.ReplaceAllStringFunc(result, func(match string) string {
		submatches := bareUriPattern.FindStringSubmatch(match)
		uri := strings.TrimRight(submatches[2], ".,;:!?")
		return fmt.Sprintf("%s[%s](%s)%s", submatches[1], extractLabel(uri), sparql.ResourceHref(uri), submatches[2][len(uri):])
	})

	return result
}

// extractLabel extracts a human-readable label from a URI (last segment after / or #).
func extractLabel(uri string) string {
	uri = strings.TrimSpace(uri)
	lastSlash := strings.LastIndex(uri, "/")
	lastHash := strings.LastIndex(uri, "#")
	pos := lastSlash
	if lastHash > pos {
		pos = lastHash
	}
	if pos >= 0 && pos < len(uri)-1 {
		label := uri[pos+1:]
		label = strings.ReplaceAll(label, "%3A", ":")
		label = strings.ReplaceAll(label, "%20", " ")
		return label
	}
	return uri
}
