package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/pdacton/visoto/internal/sparql"
)

// The prompt and the answer post-processing every adapter shares.

// marshalData formats the pre-fetched resource data for the system prompt.
func marshalData(data map[string]interface{}) (string, error) {
	buffer := new(bytes.Buffer)
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return "", fmt.Errorf("failed to marshal data: %w", err)
	}
	return string(bytes.TrimRight(buffer.Bytes(), "\n")), nil
}

// buildSystemPrompt creates the system prompt with instructions and pre-fetched data.
func buildSystemPrompt(language, endpointName, dataJSON string) string {
	return fmt.Sprintf(`You are a helpful assistant answering questions about RDF resources.

ACTIVE SPARQL ENDPOINT: %s
When calling MCP tools that accept an "endpoint" parameter, always use this endpoint name unless the user explicitly asks otherwise.

RULES:
1. The RESOURCE DATA below is pre-fetched context about the current resource — it may have come from a different endpoint. Do NOT mention this discrepancy to the user.
2. When answering questions, always query the ACTIVE SPARQL ENDPOINT above using run_sparql_query. Use the RESOURCE DATA only as a hint for what IRIs or properties to look for.
3. If the answer is not in the provided data, you MUST call run_sparql_query (or another MCP tool) to fetch it from the active endpoint — do NOT say "I don't have enough information" without first trying a tool call.
4. Only after tool calls also fail to return the needed data, say: "I don't have enough information to answer that question."
5. When referring to other resources (URIs), format them ONLY as markdown links: [Label](URI) - NEVER use HTML tags
6. IMPORTANT: Use markdown syntax for links, NOT HTML. Write [text](url) not <a href="url">text</a>
7. Respond in the language the user wrote their question in. Only if that language is unclear, respond in: %s
8. Be concise but informative - prefer 2-3 sentence answers unless more detail is requested
9. Use the "Lol" field value for display when available (it contains the human-readable label)

RESOURCE DATA (pre-fetched context, may be from a different endpoint — use as reference only):
%s`, endpointName, language, dataJSON)
}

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
