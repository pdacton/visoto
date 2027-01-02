package mcp

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/pdacton/visoto/internal/knowledge"
	"github.com/pdacton/visoto/internal/search"
	"github.com/pdacton/visoto/internal/sparql"
)

// The tools that let a model find its way in a graph it has never seen, in few
// calls and few tokens: search_by_label (which resource?), find_datasets (is
// there data about …?), describe (how is this modelled?) and visoto_help.
// Their results are plain text, not JSON: about a third of the tokens.

const (
	searchTimeout   = 25 * time.Second
	describeTimeout = 20 * time.Second
	exactGrace      = 3 * time.Second

	describeValues   = 6   // values shown per property
	describeSample   = 200 // instances or observations a profile looks at
	describeIncoming = 5000
)

// term renders a binding for a model: `label <iri>` for a resource whose label
// is known, the CURIE or IRI otherwise, and a literal with its language.
func (tc *toolContext) term(b sparql.Binding, endpointURL string) string {
	switch b.Type {
	case "uri":
		id := tc.short(b.Value, endpointURL)
		if b.DisplayText != "" && b.DisplayText != b.Value && !strings.HasSuffix(b.Value, b.DisplayText) {
			return clip(b.DisplayText, 120) + " " + id
		}
		return id
	case "bnode":
		return "[blank node]"
	}
	s := strconv.Quote(clip(b.Value, 200))
	switch {
	case b.Lang != "":
		s += "@" + b.Lang
	case b.Datatype != "" && !strings.HasSuffix(b.Datatype, "#string") && !strings.HasSuffix(b.Datatype, "#langString"):
		// A query comparing with "2008-12-31" finds no xsd:date.
		s += "^^" + tc.short(b.Datatype, endpointURL)
	}
	return s
}

// short is an IRI as a query could use it: a CURIE when a declared prefix
// fits and the rest is a plain local name, <iri> otherwise.
func (tc *toolContext) short(iri, endpointURL string) string {
	best, name := "", ""
	for _, p := range tc.cfg.PrefixesFor(endpointURL) {
		ns := strings.Trim(p.URI, "<>")
		if ns != "" && len(ns) > len(best) && strings.HasPrefix(iri, ns) {
			best, name = ns, p.Name
		}
	}
	if local := strings.TrimPrefix(iri, best); best != "" && local != "" && !strings.ContainsAny(local, "/#?%&=:,;()'!*+~@$. ") {
		return name + ":" + local
	}
	return bracketed(iri)
}

// bracketed is an IRI as a query writes it. One that is not valid, which the
// data does hold, comes back bare so that no query copies it.
func bracketed(iri string) string {
	if term, err := sparql.IRITerm(iri); err == nil {
		return term
	}
	return iri
}

// clip shortens s to n runes on one line.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// query runs one query for a tool, with labels when asked, under ctx.
func (tc *toolContext) query(ctx context.Context, q, endpoint string, labels bool) sparql.QueryResult {
	ctx, cancel := tc.queryContext(ctx)
	defer cancel()
	res, err := tc.preprocessor.ExecuteQueryWithContext(ctx, q, labels, "en", endpoint)
	if err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	return res
}

// failed is the tool error for a query that did not answer.
func (tc *toolContext) failed(res sparql.QueryResult) *goMcp.CallToolResult {
	hints := buildHints(res, tc.cfg.Application.SparqlEndpoints, tc.cfg.PrefixesFor(res.Endpoint))
	return goMcp.NewToolResultError(clip(res.Error, 400) + "\n" + strings.Join(hints, "\n"))
}

// link is the "open in Visoto" line outside clients cite; the chat turns IRIs
// into links by itself, so it is spared the tokens.
func (tc *toolContext) link(ctx context.Context, iri, endpointURL string) string {
	if compact(ctx) {
		return ""
	}
	return "visoto_link: " + tc.visotoLink(ctx, iri, endpointURL) + "\n"
}

// ---- search_by_label ----

type hit struct {
	iri, label string
	types      []string
}

// handleSearchByLabel searches with the endpoint's own full-text index (the
// one behind the site's search box), so it covers every label property and
// ranks by relevance.
func (tc *toolContext) handleSearchByLabel(ctx context.Context, request goMcp.CallToolRequest) (*goMcp.CallToolResult, error) {
	text := getStringParam(request, "text")
	if text == "" {
		return goMcp.NewToolResultError("parameter 'text' is required"), nil
	}
	class := getStringParam(request, "type_filter")
	if class != "" {
		iri, bad := tc.iriParam("type_filter", class, getStringParam(request, "endpoint"))
		if bad != nil {
			return bad, nil
		}
		class = iri
	}
	limit := min(getIntParam(request, "limit", 15), 200)

	provider, endpointURL := "sparql-query", getStringParam(request, "endpoint")
	if ep := tc.endpointConfig(endpointURL); ep != nil {
		endpointURL = ep.URL
		if ep.SearchProvider != "" {
			provider = ep.SearchProvider
		}
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	// Rows repeat a resource once per type, and equal names come in no useful
	// order, so look at many rows and let mixHits choose.
	fullText := make(chan sparql.QueryResult, 1)
	go func() {
		fullText <- search.New(tc.preprocessor.ForEndpoint(endpointURL), provider, endpointURL).
			Execute(ctx, search.SearchParams{Query: text, Class: class, Limit: max(200, limit*4)}, "en").Results
	}()
	// An exact name is found at once in any store, also one whose full-text
	// index is missing or slow; then the index only gets a moment longer.
	exact := tc.exactLabel(ctx, text, class, endpointURL)
	var res sparql.QueryResult
	if len(exact.Bindings) > 0 {
		select {
		case res = <-fullText:
		case <-time.After(exactGrace):
		}
	} else if res = <-fullText; res.Error != "" {
		return tc.failed(res), nil
	}

	hits := groupHits(sparql.QueryResult{Bindings: append(exact.Bindings, res.Bindings...)})
	if len(hits) == 0 {
		return goMcp.NewToolResultText(fmt.Sprintf("No label matches %q. Try fewer or other words, another language (de, fr, it, en), or find_datasets for a topic.", text)), nil
	}
	total := len(hits)
	hits, kinds := mixHits(hits, text, limit)
	var b strings.Builder
	switch {
	case total == len(hits):
	case kinds == 1 && class == "":
		fmt.Fprintf(&b, "%d of %d+ hits, all of one kind; search with type_filter for another kind:\n", len(hits), total)
	default:
		fmt.Fprintf(&b, "%d of %d+ hits, a few per kind; type_filter shows more of one kind:\n", len(hits), total)
	}
	for _, h := range hits {
		types := make([]string, 0, len(h.types))
		for _, t := range h.types {
			types = append(types, tc.short(t, endpointURL))
		}
		fmt.Fprintf(&b, "%s %s", clip(h.label, 160), bracketed(h.iri))
		if len(types) > 0 {
			fmt.Fprintf(&b, " a %s", strings.Join(types, ", "))
		}
		b.WriteString("\n")
		b.WriteString(tc.link(ctx, h.iri, endpointURL))
	}
	return goMcp.NewToolResultText(b.String()), nil
}

// exactLabel finds the resources with exactly this name, in the languages the
// site knows: a lookup, not a scan, in every store.
func (tc *toolContext) exactLabel(ctx context.Context, text, class, endpoint string) sparql.QueryResult {
	lit := sparql.StringLiteral(strings.Trim(text, `"`))
	values := lit
	for _, l := range []string{"de", "fr", "it", "rm", "en"} {
		values += " " + lit + "@" + l
	}
	filter := ""
	if class != "" {
		if term, err := sparql.IRITerm(class); err == nil {
			filter = "?subject a " + term + " ."
		}
	}
	return tc.query(ctx, fmt.Sprintf(`SELECT ?subject ?type ?matchedText WHERE {
  VALUES ?matchedText { %s }
  VALUES ?p { <http://www.w3.org/2000/01/rdf-schema#label> <http://schema.org/name> <https://schema.org/name> <http://www.w3.org/2004/02/skos/core#prefLabel> <http://purl.org/dc/terms/title> <http://xmlns.com/foaf/0.1/name> }
  ?subject ?p ?matchedText . %s
  OPTIONAL { ?subject a ?type }
} LIMIT 200`, values, filter), endpoint, false)
}

// groupHits folds search rows (one per subject and type) into one hit per
// subject, in rank order.
func groupHits(res sparql.QueryResult) []hit {
	var out []hit
	index := map[string]int{}
	for _, row := range res.Bindings {
		s := row["subject"]
		if s.Type != "uri" {
			continue
		}
		i, seen := index[s.Value]
		if !seen {
			i = len(out)
			index[s.Value] = i
			label := s.DisplayText
			if m := row["matchedText"]; label == "" || label == s.Value {
				label = m.Value
			}
			out = append(out, hit{iri: s.Value, label: label})
		}
		if t := row["type"].Value; t != "" && len(out[i].types) < 4 {
			dup := false
			for _, have := range out[i].types {
				dup = dup || have == t
			}
			if !dup {
				out[i].types = append(out[i].types, t)
			}
		}
	}
	return out
}

// mixHits picks at most limit hits: names equal to the search text first, and
// no kind (set of types) more than hitsPerKind times while others wait — else
// fifteen archive files called "Bern" hide the canton.
func mixHits(hits []hit, text string, limit int) (picked []hit, kinds int) {
	const hitsPerKind = 3
	text = strings.Trim(text, `"`)
	sort.SliceStable(hits, func(i, j int) bool {
		return strings.EqualFold(hits[i].label, text) && !strings.EqualFold(hits[j].label, text)
	})
	var rest []hit
	seen := map[string]int{}
	for _, h := range hits {
		types := append([]string(nil), h.types...)
		sort.Strings(types)
		kind := strings.Join(types, " ")
		if seen[kind]++; seen[kind] <= hitsPerKind {
			picked = append(picked, h)
		} else {
			rest = append(rest, h)
		}
	}
	// One kind only (a type_filter, a small source): nothing to mix.
	if len(seen) == 1 {
		picked = append(picked, rest...)
	}
	return picked[:min(limit, len(picked))], len(seen)
}

// ---- find_datasets ----

// queryFindDatasets lists catalogued datasets and cubes whose title or
// description contains one of the words. Expired cube versions are left out.
// %s: the FILTER over ?text.
const queryFindDatasets = `
SELECT ?d ?type ?p ?text WHERE {
  VALUES ?type { <https://cube.link/Cube> <http://www.w3.org/ns/dcat#Dataset> <http://rdfs.org/ns/void#Dataset> <http://schema.org/Dataset> <https://schema.org/Dataset> }
  ?d a ?type .
  VALUES ?p { <http://schema.org/name> <https://schema.org/name> <http://purl.org/dc/terms/title> <http://www.w3.org/2000/01/rdf-schema#label> <http://schema.org/description> <https://schema.org/description> <http://purl.org/dc/terms/description> }
  ?d ?p ?text .
  FILTER(%s)
  FILTER NOT EXISTS { ?d <http://schema.org/expires> ?expired }
}
LIMIT 3000
`

type dataset struct {
	iri   string
	cube  bool
	title string
	score int
}

func (tc *toolContext) handleFindDatasets(ctx context.Context, request goMcp.CallToolRequest) (*goMcp.CallToolResult, error) {
	words := splitWords(getStringParam(request, "words"))
	if len(words) == 0 {
		return goMcp.NewToolResultError("parameter 'words' is required"), nil
	}
	endpoint := getStringParam(request, "endpoint")
	limit := min(getIntParam(request, "limit", 20), 100)
	tests := make([]string, 0, len(words))
	for _, w := range words {
		tests = append(tests, "CONTAINS(LCASE(STR(?text)), "+sparql.StringLiteral(w)+")")
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	res := tc.query(ctx, fmt.Sprintf(queryFindDatasets, strings.Join(tests, " || ")), endpoint, false)
	if res.Error != "" {
		return tc.failed(res), nil
	}
	found := rankDatasets(res, words)
	if len(found) == 0 {
		return goMcp.NewToolResultText("No dataset or cube mentions these words. Try synonyms and other languages (de, fr, it, en), or search_by_label for single resources."), nil
	}
	var b strings.Builder
	if len(found) > limit {
		fmt.Fprintf(&b, "%d found, the %d best:\n", len(found), limit)
		found = found[:limit]
	}
	tc.titleDatasets(ctx, found, endpoint)
	for _, d := range found {
		kind := "dataset"
		if d.cube {
			kind = "cube"
		}
		fmt.Fprintf(&b, "%s: %s %s\n%s", kind, clip(d.title, 160), bracketed(d.iri), tc.link(ctx, d.iri, res.Endpoint))
	}
	b.WriteString("(cube = queryable figures: call describe on it for its dimensions. dataset = catalogue entry.)")
	return goMcp.NewToolResultText(b.String()), nil
}

// titleDatasets looks up the titles: a match may be in the description only, or
// in another language than the title worth showing.
func (tc *toolContext) titleDatasets(ctx context.Context, found []dataset, endpoint string) {
	var values []string
	for _, d := range found {
		if term, err := sparql.IRITerm(d.iri); err == nil {
			values = append(values, term)
		}
	}
	res := tc.query(ctx, "SELECT ?d WHERE { VALUES ?d { "+strings.Join(values, " ")+" } }", endpoint, true)
	for _, row := range res.Bindings {
		for i := range found {
			if t := row["d"].DisplayText; found[i].iri == row["d"].Value && t != "" {
				found[i].title = t
			}
		}
	}
}

// splitWords takes "forest fire, Waldbrand" apart at commas, lowercased.
func splitWords(s string) []string {
	var out []string
	for _, w := range strings.Split(s, ",") {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" && len(out) < 8 {
			out = append(out, w)
		}
	}
	return out
}

// rankDatasets folds the matching texts into one row per dataset: a match in
// the title counts more than one in the description, and a cube, which can be
// queried, comes before a catalogue entry.
func rankDatasets(res sparql.QueryResult, words []string) []dataset {
	byIRI := map[string]*dataset{}
	seen := map[string]bool{}
	for _, row := range res.Bindings {
		iri, text := row["d"].Value, row["text"].Value
		if row["d"].Type != "uri" {
			continue
		}
		d := byIRI[iri]
		if d == nil {
			d = &dataset{iri: iri}
			byIRI[iri] = d
		}
		d.cube = d.cube || row["type"].Value == "https://cube.link/Cube"
		p := row["p"].Value
		isTitle := !strings.HasSuffix(p, "escription")
		if isTitle && (d.title == "" || row["text"].Lang == "en") {
			d.title = text
		}
		for _, w := range words {
			key := fmt.Sprint(iri, "\x00", w, "\x00", isTitle)
			if !seen[key] && strings.Contains(strings.ToLower(text), w) {
				seen[key] = true
				d.score++
				if isTitle {
					d.score += 3
				}
			}
		}
	}
	out := make([]dataset, 0, len(byIRI))
	for _, d := range byIRI {
		if d.cube {
			d.score += 3
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].iri < out[j].iri
	})
	return out
}

// ---- describe ----

const (
	queryDescribeOut = `SELECT ?p ?o WHERE { %s ?p ?o } LIMIT 400`

	// The inside of a resource's blank nodes, and what kind of thing they
	// point at: a product's ingredients carry their amount and role there.
	queryDescribeNested = `SELECT ?p ?b ?q ?o ?type WHERE { %s ?p ?b . FILTER(isBlank(?b)) ?b ?q ?o . FILTER(?q != <http://www.w3.org/1999/02/22-rdf-syntax-ns#type>) OPTIONAL { ?o a ?type } } LIMIT 200`

	queryDescribeIn = `SELECT ?p (COUNT(?s) AS ?n) (SAMPLE(?s) AS ?example) WHERE { { SELECT ?s ?p WHERE { ?s ?p %s } LIMIT %d } } GROUP BY ?p ORDER BY DESC(?n)`

	// How a class is used, from a sample of its instances.
	queryClassProfile = `SELECT ?p (COUNT(DISTINCT ?s) AS ?n) (SAMPLE(?o) AS ?example) WHERE { { SELECT ?s WHERE { ?s a %s } LIMIT %d } ?s ?p ?o } GROUP BY ?p ORDER BY DESC(?n) LIMIT 40`
	queryClassTypes   = `SELECT ?t (COUNT(?s) AS ?n) WHERE { { SELECT ?s WHERE { ?s a %s } LIMIT 20000 } ?s a ?t } GROUP BY ?t ORDER BY DESC(?n) LIMIT 12`

	queryCubeDimensions = `
SELECT ?path ?name ?kind ?unit WHERE {
  %s <https://cube.link/observationConstraint> ?shape .
  ?shape <http://www.w3.org/ns/shacl#property> ?d .
  ?d <http://www.w3.org/ns/shacl#path> ?path .
  OPTIONAL { ?d <http://schema.org/name> ?name }
  OPTIONAL { ?d a ?kind }
  OPTIONAL { ?d <http://qudt.org/schema/qudt/unit>|<http://qudt.org/schema/qudt/hasUnit> ?unit }
}`
	queryCubeSample = `
SELECT DISTINCT ?p ?o WHERE {
  { SELECT ?obs WHERE { %s <https://cube.link/observationSet>/<https://cube.link/observation> ?obs } LIMIT %d }
  ?obs ?p ?o .
}
LIMIT 1500`
)

func (tc *toolContext) handleDescribe(ctx context.Context, request goMcp.CallToolRequest) (*goMcp.CallToolResult, error) {
	endpoint := getStringParam(request, "endpoint")
	value := getStringParam(request, "iri")
	if value == "" {
		return goMcp.NewToolResultError("parameter 'iri' is required"), nil
	}
	iri, bad := tc.iriParam("iri", value, endpoint)
	if bad != nil {
		return bad, nil
	}
	term, bad := iriArg("iri", iri)
	if bad != nil {
		return bad, nil
	}
	ctx, cancel := context.WithTimeout(ctx, describeTimeout)
	defer cancel()

	// What the IRI is decides what is worth saying; ask everything at once.
	var out, in, class, types, dims, nested sparql.QueryResult
	var wg sync.WaitGroup
	for dst, q := range map[*sparql.QueryResult]string{
		&out:    fmt.Sprintf(queryDescribeOut, term),
		&in:     fmt.Sprintf(queryDescribeIn, term, describeIncoming),
		&class:  fmt.Sprintf(queryClassProfile, term, describeSample),
		&types:  fmt.Sprintf(queryClassTypes, term),
		&dims:   fmt.Sprintf(queryCubeDimensions, term),
		&nested: fmt.Sprintf(queryDescribeNested, term),
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			*dst = tc.query(ctx, q, endpoint, dst == &out || dst == &in || dst == &class || dst == &nested)
		}()
	}
	wg.Wait()
	if out.Error != "" && class.Error != "" {
		return tc.failed(out), nil
	}

	var b strings.Builder
	url := out.Endpoint
	fmt.Fprintf(&b, "%s\n%s", term, tc.link(ctx, iri, url))
	switch {
	case len(dims.Bindings) > 0:
		tc.writeCube(ctx, &b, iri, term, endpoint, out, dims)
	case len(class.Bindings) > 0:
		tc.writeClass(&b, term, url, class, types)
	default:
		if len(out.Bindings) == 0 && len(in.Bindings) == 0 {
			return goMcp.NewToolResultText("Nothing is known about <" + iri + "> on this endpoint. Check the IRI, or search_by_label."), nil
		}
		tc.writeProperties(&b, out, url, describeValues)
		tc.writeNested(&b, nested, url)
		tc.writeIncoming(&b, in, url)
	}
	return goMcp.NewToolResultText(b.String()), nil
}

// writeProperties prints one line per property with its first values.
func (tc *toolContext) writeProperties(b *strings.Builder, res sparql.QueryResult, url string, max int) {
	var order []string
	values := map[string][]string{}
	for _, row := range res.Bindings {
		p := row["p"].Value
		if values[p] == nil {
			order = append(order, p)
		}
		values[p] = append(values[p], tc.term(row["o"], url))
	}
	for _, p := range order {
		v := values[p]
		more := ""
		if len(v) > max {
			more = fmt.Sprintf(" … (%d values)", len(v))
			v = v[:max]
		}
		fmt.Fprintf(b, "%s: %s%s\n", tc.short(p, url), strings.Join(v, " | "), more)
	}
}

// writeNested prints one line per blank node: its values, and the types of the
// resources it links to.
func (tc *toolContext) writeNested(b *strings.Builder, res sparql.QueryResult, url string) {
	const maxNodes, maxParts = 8, 8
	type part struct {
		text  string
		types []string
	}
	type node struct {
		prop  string
		parts []*part
		index map[string]*part
	}
	var order []*node
	nodes := map[string]*node{}
	for _, row := range res.Bindings {
		id := row["p"].Value + " " + row["b"].Value
		n := nodes[id]
		if n == nil {
			n = &node{prop: tc.short(row["p"].Value, url), index: map[string]*part{}}
			nodes[id] = n
			order = append(order, n)
		}
		text := tc.short(row["q"].Value, url) + " " + tc.term(row["o"], url)
		p := n.index[text]
		if p == nil {
			p = &part{text: text}
			n.index[text] = p
			n.parts = append(n.parts, p)
		}
		if t := row["type"].Value; t != "" && len(p.types) < 3 && !slices.Contains(p.types, tc.short(t, url)) {
			p.types = append(p.types, tc.short(t, url))
		}
	}
	if len(order) == 0 {
		return
	}
	b.WriteString("Inside the blank nodes:\n")
	for i, n := range order {
		if i == maxNodes {
			b.WriteString("…\n")
			break
		}
		var parts []string
		for _, p := range n.parts[:min(maxParts, len(n.parts))] {
			if len(p.types) > 0 {
				p.text += " (a " + strings.Join(p.types, ", ") + ")"
			}
			parts = append(parts, p.text)
		}
		fmt.Fprintf(b, "%s [ %s ]\n", n.prop, strings.Join(parts, " ; "))
	}
}

func (tc *toolContext) writeIncoming(b *strings.Builder, in sparql.QueryResult, url string) {
	if len(in.Bindings) == 0 {
		return
	}
	b.WriteString("Incoming links (property: count, e.g.):\n")
	for _, row := range in.Bindings {
		n := row["n"].Value
		if n == strconv.Itoa(describeIncoming) {
			n += "+"
		}
		fmt.Fprintf(b, "%s: %s, e.g. %s\n", tc.short(row["p"].Value, url), n, tc.term(row["example"], url))
	}
}

// writeClass prints how instances of a class look: enough to write a query.
func (tc *toolContext) writeClass(b *strings.Builder, term, url string, class, types sparql.QueryResult) {
	fmt.Fprintf(b, "Class. Properties of its instances (share of a sample, example value):\n")
	total := 0
	for _, row := range class.Bindings {
		if n, _ := strconv.Atoi(row["n"].Value); n > total {
			total = n
		}
	}
	for _, row := range class.Bindings {
		n, _ := strconv.Atoi(row["n"].Value)
		fmt.Fprintf(b, "%s: %d%%, e.g. %s\n", tc.short(row["p"].Value, url), 100*n/max(total, 1), tc.term(row["example"], url))
	}
	if len(types.Bindings) > 1 {
		b.WriteString("Types these instances also have (count, of at most 20000 looked at): ")
		var t []string
		for _, row := range types.Bindings {
			if bracketed(row["t"].Value) != term {
				t = append(t, tc.short(row["t"].Value, url)+" "+row["n"].Value)
			}
		}
		b.WriteString(strings.Join(t, ", ") + "\n")
	}
}

// writeCube prints a cube's title and dimensions with sample values, and the
// query pattern that reads its observations.
func (tc *toolContext) writeCube(ctx context.Context, b *strings.Builder, iri, term, endpoint string, out, dims sparql.QueryResult) {
	url := out.Endpoint
	title := map[string]string{}
	for _, row := range out.Bindings {
		p := row["p"].Value
		if strings.HasSuffix(p, "schema.org/name") || strings.HasSuffix(p, "schema.org/description") {
			key := p[strings.LastIndex(p, "/")+1:]
			if title[key] == "" || row["o"].Lang == "en" {
				title[key] = clip(row["o"].Value, 400)
			}
		}
	}
	fmt.Fprintf(b, "Cube: %s\n%s\n", title["name"], title["description"])

	sample := tc.query(ctx, fmt.Sprintf(queryCubeSample, term, describeSample), endpoint, true)
	values := map[string][]string{}
	for _, row := range sample.Bindings {
		if row["o"].Value != "" {
			values[row["p"].Value] = append(values[row["p"].Value], tc.term(row["o"], url))
		}
	}

	type dimension struct{ path, name, kind, unit string }
	var order []*dimension
	byPath := map[string]*dimension{}
	for _, row := range dims.Bindings {
		p := row["path"].Value
		if p == "http://www.w3.org/1999/02/22-rdf-syntax-ns#type" || p == "https://cube.link/observedBy" {
			continue
		}
		d := byPath[p]
		if d == nil {
			d = &dimension{path: p}
			byPath[p] = d
			order = append(order, d)
		}
		if n := row["name"]; n.Value != "" && (d.name == "" || n.Lang == "en") {
			d.name = n.Value
		}
		if u := row["unit"].Value; u != "" {
			d.unit = " in " + u[strings.LastIndexAny(u, "/#")+1:]
		}
		if k := row["kind"].Value; strings.HasSuffix(k, "KeyDimension") {
			d.kind = "key"
		} else if strings.HasSuffix(k, "MeasureDimension") {
			d.kind = "measure"
		}
	}
	// Keys first: they are what a query filters on.
	rank := map[string]int{"key": 0, "measure": 1, "": 2}
	sort.SliceStable(order, func(i, j int) bool { return rank[order[i].kind] < rank[order[j].kind] })

	paths := make([]string, 0, len(order))
	for _, d := range order {
		paths = append(paths, d.path)
	}
	ns := commonNamespace(paths)
	name := func(path string) string {
		if ns != "" {
			return "d:" + strings.TrimPrefix(path, ns)
		}
		return tc.short(path, url)
	}
	if ns != "" {
		fmt.Fprintf(b, "PREFIX d: %s\n", bracketed(ns))
	}
	b.WriteString("Dimensions (property, name, kind, sample values — not all values):\n")
	var last []string // dimensions without a value in the sample
	for _, d := range order {
		v := values[d.path]
		if len(v) == 0 {
			last = append(last, name(d.path))
			continue
		}
		show, more := 4, ""
		if d.kind != "key" {
			show = 2
		}
		if len(v) > show {
			v, more = v[:show], " …"
		}
		fmt.Fprintf(b, "%s %q %s%s: %s%s\n", name(d.path), d.name, d.kind, d.unit, strings.Join(v, " | "), more)
	}
	if len(last) > 0 {
		fmt.Fprintf(b, "Empty in the sample: %s\n", strings.Join(last, ", "))
	}
	fmt.Fprintf(b, "Read it with: %s <https://cube.link/observationSet>/<https://cube.link/observation> ?obs . ?obs PROPERTY ?value .\n", term)
}

// commonNamespace is the namespace most dimensions share, when every one of
// them does and the rest of each is a plain local name; else "".
func commonNamespace(iris []string) string {
	if len(iris) < 2 {
		return ""
	}
	ns := iris[0][:strings.LastIndexAny(iris[0], "/#")+1]
	for _, iri := range iris {
		local, ok := strings.CutPrefix(iri, ns)
		if !ok || local == "" || strings.ContainsAny(local, "/#?%&=:,;()'!*+~@$. ") {
			return ""
		}
	}
	return ns
}

// iriParam reads an argument that may be a CURIE of a declared prefix, a
// bracketed IRI or a plain IRI, and returns the plain IRI.
func (tc *toolContext) iriParam(name, value, endpoint string) (string, *goMcp.CallToolResult) {
	value = strings.TrimSuffix(strings.TrimPrefix(value, "<"), ">")
	prefix, local, ok := strings.Cut(value, ":")
	if ok && !strings.HasPrefix(local, "//") {
		url := ""
		if ep := tc.endpointConfig(endpoint); ep != nil {
			url = ep.URL
		}
		for _, p := range tc.cfg.PrefixesFor(url) {
			if p.Name == prefix {
				value = strings.Trim(p.URI, "<>") + local
				break
			}
		}
	}
	if _, bad := iriArg(name, value); bad != nil {
		return "", bad
	}
	return value, nil
}

// ---- visoto_help ----

func (tc *toolContext) handleHelp(_ context.Context, request goMcp.CallToolRequest) (*goMcp.CallToolResult, error) {
	topic := getStringParam(request, "topic")
	if strings.EqualFold(topic, "data") {
		if g := knowledge.DataGuide(tc.endpointConfig(getStringParam(request, "endpoint"))); g != "" {
			return goMcp.NewToolResultText(g), nil
		}
		return goMcp.NewToolResultText("There is no guide to this endpoint's data. Use discover_classes, then describe on a class."), nil
	}
	text, _ := knowledge.Help(topic)
	return goMcp.NewToolResultText(text), nil
}

// helpTopics lists the topics for the tool description.
func helpTopics() string {
	var ids []string
	for _, t := range knowledge.Topics() {
		ids = append(ids, t.ID)
	}
	return strings.Join(ids, ", ")
}
