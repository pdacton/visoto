package proptable

import (
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/sparql"
)

func picked(stats []PropertyStat) (string, bool) {
	cols, identifier := AutoColumns(stats,
		map[string]bool{"http://ex/name": true}, map[string]bool{"http://ex/identifier": true})
	var out []string
	for _, c := range cols {
		out = append(out, localName(c.IRI))
	}
	return strings.Join(out, " "), identifier
}

func stat(name string, subjects int, lo, hi string) PropertyStat {
	return PropertyStat{IRI: "http://ex/" + name, Subjects: subjects, Min: lo, Max: hi}
}

func TestAutoColumnsSkipsWhatSaysNothing(t *testing.T) {
	got, identifier := picked([]PropertyStat{
		{IRI: rdfType, Subjects: 1000, Min: "a", Max: "b"},
		stat("name", 1000, "a", "b"),
		stat("constant", 1000, "a", "a"),
		stat("blank", 1000, "", ""),
		stat("street", 990, "a", "b"),
		{IRI: "http://other/street", Subjects: 980, Min: "a", Max: "b"},
		stat("half", 500, "a", "b"),
		stat("rare", 499, "a", "b"),
		stat("identifier", 3, "1", "9"),
	})
	if got != "street half" || !identifier {
		t.Errorf("got %q, identifier %v; want \"street half\", true", got, identifier)
	}
}

func TestAutoColumnsLimitsDatesAndTotal(t *testing.T) {
	date := func(n string) PropertyStat { return stat(n, 1000, "2020-01-01", "2026-01-01T10:00:00Z") }
	got, _ := picked([]PropertyStat{date("created"), date("dateModified"), date("expires"), date("issued"), date("modified"), stat("status", 900, "a", "b")})
	if got != "dateModified issued status" {
		t.Errorf("dates: got %q", got)
	}
	if got, _ := picked([]PropertyStat{date("born"), date("died"), date("buried")}); got != "born died" {
		t.Errorf("other dates: got %q", got)
	}
	var many []PropertyStat
	for _, n := range strings.Split("abcdefghijkl", "") {
		many = append(many, stat(n, 1000, "a", "b"))
	}
	if got, _ := picked(many); got != "a b c d e f g h" {
		t.Errorf("total: got %q", got)
	}
	if got, _ := picked(append(many, stat("identifier", 900, "a", "b"))); got != "a b c d e f g" {
		t.Errorf("the identifier counts: got %q", got)
	}
}

func TestAutoColumnsQueryHasOneDistinctCount(t *testing.T) {
	q, err := AutoColumnsQuery(sparql.MustIRI("http://ex/C"))
	if err != nil || strings.Count(q, "COUNT(DISTINCT") != 1 || !strings.Contains(q, "LIMIT 1000 }") {
		t.Errorf("%v\n%s", err, q)
	}
	if _, err := AutoColumnsQuery(sparql.IRI{}); err == nil {
		t.Error("no class: want an error")
	}
}
