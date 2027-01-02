package proptable

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pdacton/visoto/internal/sparql"
)

// Choosing the columns of a class nobody wrote a seed list for, from the same
// sample of entities the column picker lists properties from.

const (
	// MaxAutoColumns bounds the chosen columns, the identifier included.
	MaxAutoColumns = 8
	// maxAutoDates keeps the many dates of a catalog record (created, issued,
	// modified, published, expires, …) from filling the table.
	maxAutoDates = 2
)

// PropertyStat is what the sample says about one property.
type PropertyStat struct {
	IRI      string
	Label    string
	Subjects int // entities carrying it
	// Min and Max are the outermost values as strings; equal when every value is
	// the same. Both are empty for blank nodes, which have no string form.
	Min, Max string
}

// AutoColumnsQuery samples the class like PropertiesQuery and adds each
// property's smallest and largest value.
//
// Do not add a COUNT(DISTINCT ?o): next to COUNT(DISTINCT ?s) it makes Virtuoso
// (Fedlex) return garbage for both.
func AutoColumnsQuery(class sparql.IRI) (string, error) {
	if class.IsZero() {
		return "", fmt.Errorf("class IRI is required")
	}
	return "SELECT ?property (COUNT(DISTINCT ?s) AS ?subjects) (MIN(STR(?o)) AS ?min) (MAX(STR(?o)) AS ?max) WHERE {\n" +
		"  { SELECT DISTINCT ?s WHERE { ?s a " + class.Term() + " } LIMIT " + strconv.Itoa(SampleSize) + " }\n  ?s ?property ?o .\n" +
		"} GROUP BY ?property ORDER BY DESC(?subjects) ?property LIMIT 1000", nil
}

// AutoColumns picks the columns from stats, which are ordered by use. names are
// the properties the entity column already shows, identifiers the ones a single
// identifier column stands for; identifier reports whether the sample has one.
//
// Skipped: rdf:type, names, blank nodes, a property on fewer than half of the
// entities, one with the same value everywhere, and a second property of the same
// local name (schema:sameAs next to owl:sameAs).
func AutoColumns(stats []PropertyStat, names, identifiers map[string]bool) (picked []PropertyStat, identifier bool) {
	sampled := 0
	for _, s := range stats {
		sampled = max(sampled, s.Subjects)
		identifier = identifier || identifiers[s.IRI]
	}
	room := MaxAutoColumns
	if identifier {
		room--
	}
	seen := map[string]bool{}
	var candidates []PropertyStat
	for _, s := range stats {
		name := localName(s.IRI)
		if s.IRI == rdfType || names[s.IRI] || identifiers[s.IRI] || seen[name] ||
			s.Subjects*2 < sampled || s.Min == s.Max {
			continue
		}
		seen[name] = true
		candidates = append(candidates, s)
	}
	dates := autoDates(candidates)
	for _, s := range candidates {
		if len(picked) < room && (!isDate(s) || dates[s.IRI]) {
			picked = append(picked, s)
		}
	}
	return picked, identifier
}

const rdfType = "http://www.w3.org/1999/02/22-rdf-syntax-ns#type"

// autoDates selects the date columns to keep: when it changed and when it came
// out say most, then whatever is used most.
func autoDates(candidates []PropertyStat) map[string]bool {
	keep := map[string]bool{}
	take := func(wanted ...string) {
		for _, s := range candidates {
			if len(keep) >= maxAutoDates {
				return
			}
			if !isDate(s) || keep[s.IRI] {
				continue
			}
			if len(wanted) == 0 {
				keep[s.IRI] = true
				continue
			}
			for _, w := range wanted {
				if localName(s.IRI) == w {
					keep[s.IRI] = true
					return // one per meaning
				}
			}
		}
	}
	take("modified", "dateModified")
	take("issued", "datePublished")
	take()
	return keep
}

var isoDate = regexp.MustCompile(`^-?\d{4}-\d{2}-\d{2}`)

func isDate(s PropertyStat) bool { return isoDate.MatchString(s.Min) && isoDate.MatchString(s.Max) }

func localName(iri string) string {
	return iri[strings.LastIndexAny(iri, "/#:")+1:]
}
