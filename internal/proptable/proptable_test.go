package proptable

import (
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/facet"
	"github.com/pdacton/visoto/internal/sparql"
)

func TestParsePath(t *testing.T) {
	for in, want := range map[string]string{
		"http://ex/a":             "<http://ex/a>",
		"http://ex/a>http://ex/b": "<http://ex/a>/<http://ex/b>",
	} {
		if got, err := ParsePath(in); err != nil || got != want {
			t.Errorf("ParsePath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Request input: anything but one or two IRIs is refused.
	for _, in := range []string{"", "schema name", "http://ex/a>http://ex/b>http://ex/c",
		"http://ex/a> ?x . ?s ?p ?o", "http://ex/a|http://ex/b", "http://ex/a>", "a/b"} {
		if got, err := ParsePath(in); err == nil {
			t.Errorf("ParsePath(%q) = %q, want an error", in, got)
		}
	}
}

func request() Request {
	return Request{
		Class:     sparql.MustIRI("http://ex/C"),
		LabelPath: "rdfs:label|schema:name",
		Max:       500,
		Columns: []Column{
			{Path: "<http://ex/name>", Type: facet.TypeString},
			{Path: "<http://ex/place>", Type: facet.TypeIRI},
			{Path: "<http://ex/size>", Type: facet.TypeNumber},
		},
	}
}

func TestQueryIsFlatAndBounded(t *testing.T) {
	q, err := request().Query()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"SELECT DISTINCT ?key WHERE", "LIMIT 500", "{ ?key a <http://ex/C> . }",
		"UNION { ?key <http://ex/place> ?v . BIND(1 AS ?col)",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("missing %q in\n%s", want, q)
		}
	}
	for _, bad := range []string{"GROUP", "OPTIONAL"} {
		if strings.Contains(q, bad) {
			t.Errorf("%s in\n%s", bad, q)
		}
	}
}

// The search is an OR over the visible text, the filters are ANDed to it, and
// each names its own property.
func TestSearchAndFiltersCombine(t *testing.T) {
	r := request()
	r.Term = `Zü"rich`
	r.Filters = []facet.FacetConstraint{
		{Spec: facet.FacetSpec{Var: "c1", Path: "<http://ex/place>", Type: facet.TypeIRI, Control: facet.ControlText}, Values: []string{"bern"}},
		{Spec: facet.FacetSpec{Var: "c2", Path: "<http://ex/size>", Type: facet.TypeNumber, Control: facet.ControlRange}, Values: []string{"5", ""}, NoValue: true},
	}
	q, err := r.Query()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`?key rdfs:label ?m . FILTER(CONTAINS(LCASE(STR(?m)), "zü\"rich"))`,
		"?key schema:name ?m .", "?key <http://ex/name> ?m .", "?key <http://ex/size> ?m .",
		"?x <http://ex/place> ?o } } ?o (rdfs:label|schema:name) ?m",
		"{ SELECT DISTINCT ?o0 WHERE { ?x a <http://ex/C> . ?x <http://ex/place> ?o0 } } ?o0 (rdfs:label|schema:name) ?m",
		"?key <http://ex/place> ?o0 .",
		"|| NOT EXISTS { ?key <http://ex/size> ?__facet_c2 })",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("missing %q in\n%s", want, q)
		}
	}
}

func TestQueryRejectsBadInput(t *testing.T) {
	r := request()
	r.Class = sparql.IRI{}
	if _, err := r.Query(); err == nil {
		t.Error("no class: want an error")
	}
	r = request()
	r.Filters = []facet.FacetConstraint{{Spec: facet.FacetSpec{Var: "c2", Path: "<http://ex/size>",
		Type: facet.TypeNumber, Control: facet.ControlRange}, Values: []string{"1) || (1=1", ""}}}
	if _, err := r.Query(); err == nil {
		t.Error("malformed range bound: want an error")
	}
}

func TestPack(t *testing.T) {
	uri := func(v string) sparql.Binding { return sparql.Binding{Type: "uri", Value: v} }
	lit := func(v string) sparql.Binding { return sparql.Binding{Type: "literal", Value: v} }
	got := Pack(sparql.QueryResult{Bindings: []map[string]sparql.Binding{
		{"key": uri("e1")},
		{"key": uri("e2")},
		{"key": uri("e1"), "col": lit("0"), "v": lit("a")},
		{"key": uri("e1"), "col": lit("0"), "v": lit("b")},
		{"key": uri("e1"), "col": lit("0"), "v": lit("a")}, // same triple, second graph
		{"key": uri("e1"), "col": lit("7"), "v": lit("a")}, // no such column
	}}, 1)
	if len(got.Keys) != 2 || len(got.Cells) != 2 || len(got.Terms) != 4 {
		t.Errorf("got %d keys, %d cells, %d terms: %+v", len(got.Keys), len(got.Cells), len(got.Terms), got)
	}
}

func TestFillEmptyCells(t *testing.T) {
	table := Table{
		Terms: []sparql.Binding{{Type: "uri", Value: "e1"}, {Type: "uri", Value: "e2"}, {Type: "bnode", Value: "b"}, {Type: "literal", Value: "a"}},
		Keys:  []int{0, 1, 2},
		Cells: [][3]int{{0, 1, 3}, {1, 0, 3}},
	}
	if got := table.Empty(1); len(got) != 1 || got[0] != "e2" {
		t.Fatalf("Empty(1) = %v, want [e2]", got)
	}
	table.Fill(1, map[string]string{"e2": "deutsch"})
	last := table.Cells[len(table.Cells)-1]
	if len(table.Cells) != 3 || last[0] != 1 || last[1] != 1 || table.Terms[last[2]].DisplayText != "deutsch" {
		t.Errorf("after Fill: %+v", table)
	}
	if got := table.Empty(1); len(got) != 0 {
		t.Errorf("Empty(1) after Fill = %v", got)
	}
}
