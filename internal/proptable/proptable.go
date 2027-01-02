// Package proptable builds the queries behind the propertyTable partial: a
// table of a class's instances whose columns are a LIST OF PROPERTIES rather
// than the projection of a hand-written query.
//
// Nothing here rewrites SPARQL. The list of columns, the active filters and the
// search term go in, one query comes out, so a column can be added or removed at
// will and every filter names the property it constrains.
//
// The query has two halves:
//
//	{ SELECT DISTINCT ?key WHERE { <membership, search, filters> } LIMIT n }
//	{ ?key a <class> } UNION { ?key <path0> ?v BIND(0 AS ?col) } UNION …
//
// The result is flat — one (?key, ?col, ?v) row per value. That is deliberate:
// one OPTIONAL per column would multiply a row by every multi-valued property
// (3 identifiers × 3 types × …), and GROUP BY/GROUP_CONCAT makes the endpoint
// pay for what the browser does for free. static/js/property-table-model.js
// groups the values into cells.
//
// DISTINCT in the key half is load-bearing: without it, stores are free to apply
// the LIMIT to joined rows (LINDAS returned 18 entities for LIMIT 200).
package proptable

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pdacton/visoto/internal/facet"
	"github.com/pdacton/visoto/internal/sparql"
)

const (
	// KeyVar is the entity each table row stands for.
	KeyVar = "key"
	// MaxColumns bounds the number of UNION legs one request can ask for.
	MaxColumns = 30
	// MaxCells bounds the flat result. Hitting it cuts entities' values off, so
	// the caller must report the table as incomplete.
	MaxCells = 400000
	// SampleSize is how many entities property discovery looks at by default.
	SampleSize = 1000
)

// pathSep separates the two hops of a user-picked column on the wire. ">" is
// illegal inside an IRI, so it cannot occur in either of them.
const pathSep = ">"

// Column is one property column.
type Column struct {
	Path string // SPARQL property path from the entity to the value
	Type string // facet.Type*, or "" when the client has not seen a value yet
}

// ParsePath turns a user-picked column — "<iri>" or "<iri>><iri>" without the
// brackets — into a property path. This is request input: each hop must be a
// valid IRI, and nothing but one property or a two-step sequence is accepted.
func ParsePath(raw string) (string, error) {
	hops := strings.Split(raw, pathSep)
	if len(hops) > 2 {
		return "", fmt.Errorf("column %q: at most one hop to a linked entity", raw)
	}
	terms := make([]string, len(hops))
	for i, hop := range hops {
		iri, err := sparql.ParseIRI(hop)
		if err != nil {
			return "", fmt.Errorf("column: %w", err)
		}
		terms[i] = iri.Term()
	}
	return strings.Join(terms, "/"), nil
}

// Request is everything one table load depends on.
type Request struct {
	Class     sparql.IRI
	Columns   []Column
	Filters   []facet.FacetConstraint // ANDed; each Spec.Path starts at the entity
	Term      string                  // search box; ORed over the label and every column
	LabelPath string                  // the "label" magic property, an alternation
	Max       int                     // entities loaded at most
}

// Query builds the flat table query.
func (r Request) Query() (string, error) {
	if r.Class.IsZero() {
		return "", fmt.Errorf("class IRI is required")
	}
	if len(r.Columns) > MaxColumns {
		return "", fmt.Errorf("at most %d columns", MaxColumns)
	}
	keys, err := r.keyPattern()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SELECT ?key ?col ?v WHERE {\n  { SELECT DISTINCT ?key WHERE {\n%s  } LIMIT %d }\n", keys, r.Max)
	// The bare membership leg keeps an entity that has no value in any column.
	fmt.Fprintf(&b, "  { %s }\n", r.membership())
	for i, col := range r.Columns {
		fmt.Fprintf(&b, "  UNION { ?key %s ?v . BIND(%d AS ?col) "+
			"FILTER(!isLiteral(?v) || lang(?v) = \"\" || langMatches(lang(?v), visoto:dispLang)) }\n", col.Path, i)
	}
	fmt.Fprintf(&b, "} LIMIT %d", MaxCells)
	return b.String(), nil
}

func (r Request) membership() string { return "?key a " + r.Class.Term() + " ." }

// keyPattern selects the entities: class membership, or the search legs (which
// each imply it), narrowed by every filter.
func (r Request) keyPattern() (string, error) {
	var b strings.Builder
	if term := strings.TrimSpace(r.Term); term != "" {
		b.WriteString("    " + strings.Join(r.searchLegs(term), "\n    UNION ") + "\n")
	} else {
		b.WriteString("    " + r.membership() + "\n")
	}
	for i, con := range r.Filters {
		f, err := r.filterPattern(i, con)
		if err != nil {
			return "", err
		}
		if f != "" {
			b.WriteString("    " + f + "\n")
		}
	}
	return b.String(), nil
}

// filterPattern narrows ?key by one constraint. A text filter on an IRI column
// tests the linked entity's label, which is what the cell shows.
func (r Request) filterPattern(i int, con facet.FacetConstraint) (string, error) {
	if con.Spec.Control != facet.ControlText || con.Spec.Type != facet.TypeIRI {
		return facet.MemberFilter(KeyVar, con)
	}
	if con.HasNoValue() {
		// "or no value" needs the disjunction of one FILTER over the entity.
		con.Spec.Path = "(" + con.Spec.Path + ")/(" + r.LabelPath + ")"
		return facet.MemberFilter(KeyVar, con)
	}
	if len(con.Values) == 0 || strings.TrimSpace(con.Values[0]) == "" {
		return "", nil
	}
	return r.linkedMatch(con.Spec.Path, strings.TrimSpace(con.Values[0]), "?o"+strconv.Itoa(i)), nil
}

// linkedMatch binds ?key to the entities whose linked entity has the term in its
// label. It finds the matching linked entities first and walks back: usually they
// are few compared to the rows pointing at them, and testing the label per entity
// instead took over 30s rather than 5s on the 800k organisations of LINDAS.
func (r Request) linkedMatch(path, term, obj string) string {
	return fmt.Sprintf(
		"{ SELECT DISTINCT %[1]s WHERE { { SELECT DISTINCT %[1]s WHERE { ?x a %[2]s . ?x %[3]s %[1]s } } %[1]s (%[4]s) ?m . %[5]s } } ?key %[3]s %[1]s .",
		obj, r.Class.Term(), path, r.LabelPath, facet.PortableTextMatch("?m", term))
}

// searchLegs returns one UNION branch per place the term may occur: the IRI, the
// entity's label, each literal column, and the label behind each IRI column.
//
// One branch per PROPERTY, each carrying its own membership triple and FILTER, is
// the fast shape: over the 800k Zefix organisations of LINDAS it ran in about a
// third of the time of a single pattern over an alternation (or VALUES ?p).
func (r Request) searchLegs(term string) []string {
	contains := func(expr string) string { return facet.PortableTextMatch(expr, term) }
	legs := []string{fmt.Sprintf("{ %s %s }", r.membership(), contains("?key"))}

	seen := map[string]bool{}
	literal := func(path string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		legs = append(legs, fmt.Sprintf("{ %s ?key %s ?m . %s }", r.membership(), path, contains("?m")))
	}
	for _, p := range splitAlternation(r.LabelPath) {
		literal(p)
	}
	for _, col := range r.Columns {
		if col.Type != facet.TypeIRI {
			// Numbers and dates too: a postal code or a UID reads as a number, and
			// the browser's own search over a fully loaded class matches any text.
			literal(col.Path)
			continue
		}
		legs = append(legs, fmt.Sprintf("{ %s %s }", r.linkedMatch(col.Path, term, "?o"), r.membership()))
	}
	return legs
}

// splitAlternation splits a plain alternation ("a|b|c") into its alternatives.
// Anything with grouping or IRIs in brackets is kept whole.
func splitAlternation(path string) []string {
	if strings.ContainsAny(path, "()<>") {
		return []string{"(" + path + ")"}
	}
	parts := strings.Split(path, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// PropertiesQuery lists the properties of the class's instances or, with via
// set, of the entities they link to through that property. Unless full is set it
// looks at a sample of entities, so a rare property can be missing.
func PropertiesQuery(class, via sparql.IRI, full bool) (string, error) {
	if class.IsZero() {
		return "", fmt.Errorf("class IRI is required")
	}
	subjects := "?s a " + class.Term()
	if !via.IsZero() {
		subjects = fmt.Sprintf("?x a %s . ?x %s ?s . FILTER(!isLiteral(?s))", class.Term(), via.Term())
	}
	limit := ""
	if !full {
		limit = " LIMIT " + strconv.Itoa(SampleSize)
	}
	return fmt.Sprintf("SELECT ?property (COUNT(DISTINCT ?s) AS ?subjects) (SUM(IF(isLiteral(?o), 0, 1)) AS ?links) WHERE {\n"+
		"  { SELECT DISTINCT ?s WHERE { %s }%s }\n  ?s ?property ?o .\n"+
		"} GROUP BY ?property ORDER BY DESC(?subjects) ?property LIMIT 1000", subjects, limit), nil
}

// Table is the compact wire form of a flat result. Every distinct value appears
// once in Terms; Keys and Cells refer to it by index, which keeps a 20 000-entity
// load several times smaller than repeating the bindings per row.
type Table struct {
	Terms []sparql.Binding `json:"terms"`
	Keys  []int            `json:"keys"`  // term index per entity, in result order
	Cells [][3]int         `json:"cells"` // [entity index, column index, term index]
}

// Pack converts the flat (?key ?col ?v) result.
func Pack(res sparql.QueryResult, columns int) Table {
	t := Table{Terms: []sparql.Binding{}, Keys: []int{}, Cells: [][3]int{}}
	terms := map[sparql.Binding]int{}
	term := func(b sparql.Binding) int {
		i, ok := terms[b]
		if !ok {
			i = len(t.Terms)
			terms[b] = i
			t.Terms = append(t.Terms, b)
		}
		return i
	}
	rows := map[int]int{}
	// The same triple in two named graphs, or two paths to one value, is one value.
	seen := map[[3]int]bool{}
	for _, b := range res.Bindings {
		key, ok := b[KeyVar]
		if !ok {
			continue
		}
		ki := term(key)
		row, ok := rows[ki]
		if !ok {
			row = len(t.Keys)
			rows[ki] = row
			t.Keys = append(t.Keys, ki)
		}
		v, bound := b["v"]
		if !bound {
			continue
		}
		col, err := strconv.Atoi(b["col"].Value)
		if err != nil || col < 0 || col >= columns {
			continue
		}
		cell := [3]int{row, col, term(v)}
		if !seen[cell] {
			seen[cell] = true
			t.Cells = append(t.Cells, cell)
		}
	}
	return t
}

// Empty returns the IRIs of the entities without a value in column col.
func (t Table) Empty(col int) []string {
	filled := make([]bool, len(t.Keys))
	for _, c := range t.Cells {
		if c[1] == col {
			filled[c[0]] = true
		}
	}
	var iris []string
	for row, k := range t.Keys {
		if !filled[row] && t.Terms[k].Type == "uri" {
			iris = append(iris, t.Terms[k].Value)
		}
	}
	return iris
}

// Fill adds one literal per entity IRI to column col.
func (t *Table) Fill(col int, values map[string]string) {
	for row, k := range t.Keys {
		v, ok := values[t.Terms[k].Value]
		if !ok || t.Terms[k].Type != "uri" {
			continue
		}
		t.Cells = append(t.Cells, [3]int{row, col, len(t.Terms)})
		t.Terms = append(t.Terms, sparql.Binding{Type: "literal", Value: v, DisplayText: v})
	}
}
