// Package knowledge is what Visoto tells an AI model about itself: a handbook
// of how to use the site (help.md, one section per topic) and a short guide to
// the data behind an endpoint (guides/<tag or slug>.md). Both feed the built-in
// assistant and the MCP server, so an outside model gets the same head start.
//
// The files are embedded: they are prompt text, versioned with the tools they
// describe, not site content.
package knowledge

import (
	"embed"
	"fmt"
	"strings"

	"github.com/pdacton/visoto/internal/config"
)

//go:embed help.md guides/*.md
var files embed.FS

// Topic is one section of the handbook.
type Topic struct {
	ID    string // the word in brackets: "## [graph] Graph view: …"
	Title string
	Text  string
}

var topics = parseTopics(mustRead("help.md"))

func mustRead(name string) string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic(err) // embedded: cannot fail at run time
	}
	return string(b)
}

// parseTopics splits the handbook at its "## [id] Title" headings.
func parseTopics(md string) []Topic {
	var out []Topic
	for _, part := range strings.Split("\n"+md, "\n## [")[1:] {
		head, body, _ := strings.Cut(part, "\n")
		id, title, _ := strings.Cut(head, "] ")
		out = append(out, Topic{ID: id, Title: title, Text: strings.TrimSpace(body)})
	}
	return out
}

// Topics lists the handbook's sections in order.
func Topics() []Topic { return topics }

// Help returns one section of the handbook, or the list of topics when there
// is no such section.
func Help(id string) (text string, ok bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, t := range topics {
		if t.ID == id {
			return "# " + t.Title + "\n" + t.Text, true
		}
	}
	var b strings.Builder
	b.WriteString("Topics:\n")
	for _, t := range topics {
		fmt.Fprintf(&b, "- %s: %s\n", t.ID, t.Title)
	}
	return b.String(), false
}

// DataGuide returns the guide to an endpoint's data: the one named after its
// slug, else after its tag (all LINDAS environments share one), else "".
func DataGuide(ep *config.SparqlEndpoint) string {
	if ep == nil {
		return ""
	}
	for _, name := range []string{ep.Slug, ep.Tag} {
		if name == "" || strings.ContainsAny(name, "/\\") {
			continue
		}
		if b, err := files.ReadFile("guides/" + name + ".md"); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}
