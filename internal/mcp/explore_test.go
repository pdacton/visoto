package mcp

import (
	"context"
	"strings"
	"testing"

	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

func uri(v string) sparql.Binding { return sparql.Binding{Type: "uri", Value: v, DisplayText: v} }
func lit(v string) sparql.Binding { return sparql.Binding{Type: "literal", Value: v, DisplayText: v} }

// Fifteen archive files called after a place must not hide the place.
func TestMixHitsShowsEveryKind(t *testing.T) {
	var hits []hit
	for _, n := range strings.Split("abcdefghijklmno", "") {
		hits = append(hits, hit{iri: "file/" + n, label: "Köniz " + n, types: []string{"RecordSet"}})
	}
	hits = append(hits, hit{iri: "municipality", label: "Köniz", types: []string{"Municipality"}})
	got, kinds := mixHits(hits, "köniz", 10)
	if kinds != 2 || len(got) != 4 || got[0].iri != "municipality" {
		t.Errorf("kinds %d, got %+v", kinds, got)
	}
	if got, _ := mixHits(hits[1:], "file", 10); len(got) != 10 {
		t.Errorf("one kind only: want the limit filled, got %d", len(got))
	}
}

func TestGroupHits(t *testing.T) {
	got := groupHits(sparql.QueryResult{Bindings: []map[string]sparql.Binding{
		{"subject": uri("u:1"), "type": uri("t:A"), "matchedText": lit("One")},
		{"subject": uri("u:1"), "type": uri("t:B"), "matchedText": lit("One")},
		{"subject": uri("u:1"), "type": uri("t:B"), "matchedText": lit("One")},
		{"subject": {Type: "bnode", Value: "b0"}, "matchedText": lit("x")},
	}})
	if len(got) != 1 || got[0].label != "One" || len(got[0].types) != 2 {
		t.Errorf("got %+v", got)
	}
}

// A title counts more than a description, a cube more than a catalogue entry.
func TestRankDatasets(t *testing.T) {
	row := func(d, typ, p, text string) map[string]sparql.Binding {
		return map[string]sparql.Binding{"d": uri(d), "type": uri(typ), "p": uri(p), "text": lit(text)}
	}
	const name, desc = "http://schema.org/name", "http://schema.org/description"
	const cube, dcat = "https://cube.link/Cube", "http://www.w3.org/ns/dcat#Dataset"
	got := rankDatasets(sparql.QueryResult{Bindings: []map[string]sparql.Binding{
		row("d:mentioned", dcat, desc, "Also about forest"),
		row("d:titled", dcat, name, "Forest fires"),
		row("d:cube", cube, name, "Forest fire danger"),
	}}, splitWords("Forest, waldbrand"))
	if len(got) != 3 || got[0].iri != "d:cube" || got[1].iri != "d:titled" || got[2].iri != "d:mentioned" {
		t.Errorf("got %+v", got)
	}
}

func TestCommonNamespace(t *testing.T) {
	for want, iris := range map[string][]string{
		"https://x/dim/": {"https://x/dim/a", "https://x/dim/b"},
		"":               {"https://x/dim/a", "https://y/b"},
	} {
		if got := commonNamespace(iris); got != want {
			t.Errorf("%v: got %q", iris, got)
		}
	}
	if got := commonNamespace([]string{"https://x/a", "https://x/b/c"}); got != "" {
		t.Errorf("a path below the namespace is no local name: got %q", got)
	}
}

func TestCompactResultKeepsColumnsTheFirstRowLacks(t *testing.T) {
	res := compactResult(toolResult{Results: []map[string]any{
		{"a": "1"}, {"a": "2", "b": "3", "a_visoto_link": "/resource"},
	}})
	if got := res.Content[0].(goMcp.TextContent).Text; got != "a\tb\n1\t\n2\t3\n" {
		t.Errorf("got %q", got)
	}
}

// Naming an endpoint by its slug must not get around the store's guard.
func TestSlugIsGuarded(t *testing.T) {
	s := chatServer()
	for slug, want := range map[string]string{"secret": "not allowed", "noai": "external AI"} {
		for _, tool := range []string{"describe", "find_datasets", "search_by_label", "run_sparql_query"} {
			out, isErr := s.ChatCall(context.Background(), tool, map[string]any{"endpoint": slug, "iri": "http://x/a", "words": "a", "text": "a", "query": "ASK {}"})
			if !isErr || !strings.Contains(out, want) {
				t.Errorf("%s on %s: %v %q", tool, slug, isErr, out)
			}
		}
	}
}

func TestMergeLanguages(t *testing.T) {
	tag := func(v, lang string) sparql.Binding { return sparql.Binding{Type: "literal", Value: v, Lang: lang} }
	res := sparql.QueryResult{Vars: []string{"s", "crop", "pest"}}
	for _, c := range []sparql.Binding{tag("Rübe", "de"), tag("betterave", "fr")} {
		for _, p := range []sparql.Binding{tag("Wurzelbrand", "de"), tag("pied noir", "fr")} {
			res.Bindings = append(res.Bindings, map[string]sparql.Binding{"s": uri("u:1"), "crop": c, "pest": p})
		}
	}
	got := mergeLanguages(res)
	if len(got) != 1 || got[0]["crop"].Value != "Rübe@de | betterave@fr" || got[0]["pest"].Value != "Wurzelbrand@de | pied noir@fr" {
		t.Errorf("got %+v", got)
	}

	// Two values in one language are two facts.
	res.Bindings = append(res.Bindings, map[string]sparql.Binding{"s": uri("u:1"), "crop": tag("Mais", "de"), "pest": tag("Rost", "de")})
	if got := mergeLanguages(res); len(got) != 5 {
		t.Errorf("rows with different facts were merged: %+v", got)
	}

	// Without another column nothing says the rows belong together.
	names := sparql.QueryResult{Vars: []string{"n"}, Bindings: []map[string]sparql.Binding{{"n": tag("Bern", "de")}, {"n": tag("Genève", "fr")}}}
	if got := mergeLanguages(names); len(got) != 2 {
		t.Errorf("unrelated names were merged: %+v", got)
	}
}

func TestTermShowsDatatypes(t *testing.T) {
	tc := &toolContext{cfg: &config.Config{}}
	date := sparql.Binding{Type: "literal", Value: "2008-12-31", Datatype: "http://www.w3.org/2001/XMLSchema#date"}
	if got := tc.term(date, ""); got != `"2008-12-31"^^<http://www.w3.org/2001/XMLSchema#date>` {
		t.Errorf("got %s", got)
	}
	date.Datatype = "http://www.w3.org/2001/XMLSchema#string"
	if got := tc.term(date, ""); got != `"2008-12-31"` {
		t.Errorf("got %s", got)
	}
}

func TestWriteNested(t *testing.T) {
	tc := &toolContext{cfg: &config.Config{}}
	bn := sparql.Binding{Type: "bnode", Value: "b0"}
	var b strings.Builder
	tc.writeNested(&b, sparql.QueryResult{Bindings: []map[string]sparql.Binding{
		{"p": uri("http://x/part"), "b": bn, "q": uri("http://x/share"), "o": lit("35.2")},
		{"p": uri("http://x/part"), "b": bn, "q": uri("http://x/of"), "o": uri("http://x/s"), "type": uri("http://x/ActiveSubstance")},
	}}, "")
	want := "Inside the blank nodes:\n<http://x/part> [ <http://x/share> \"35.2\" ; <http://x/of> <http://x/s> (a <http://x/ActiveSubstance>) ]\n"
	if b.String() != want {
		t.Errorf("\n got %q\nwant %q", b.String(), want)
	}
}

func TestFinalLimit(t *testing.T) {
	if m := finalLimit.FindStringSubmatch("SELECT * { ?s ?p ?o } limit 15\n"); m == nil || m[1] != "15" {
		t.Errorf("got %v", m)
	}
	if finalLimit.MatchString("SELECT * { { SELECT ?s { ?s ?p ?o } LIMIT 5 } }") {
		t.Error("a subselect's LIMIT is not the query's")
	}
}
