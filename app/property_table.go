package app

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/column"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/facet"
	"github.com/pdacton/visoto/internal/parser"
	"github.com/pdacton/visoto/internal/proptable"
	"github.com/pdacton/visoto/internal/sparql"
)

// The routes behind the propertyTable partial. Its columns are a list of
// properties carried in the URL (?col=, in display order), so the query is
// generated (internal/proptable) instead of being looked up and rewritten.

// declaredColumnPrefix marks a ?col= that names a <sparql-column> of the page
// rather than a property IRI. A declared path may be any property path, so it is
// resolved here from the template and never accepted from the request.
const declaredColumnPrefix = "@"

// resolveColumn turns one ?col= value into its column. The value is
// "[<type> ]<column>": an optional value type the client read off the data, then
// "@var" or one or two property IRIs (proptable.ParsePath). A space cannot occur
// in an IRI, so the split is unambiguous.
func resolveColumn(c *gin.Context, raw string) (column.Spec, error) {
	typ, name, typed := strings.Cut(raw, " ")
	if !typed {
		typ, name = "", raw
	}
	var spec column.Spec
	if declared, ok := strings.CutPrefix(name, declaredColumnPrefix); ok {
		spec, ok = findColumn(c.Query("src"), c.Param("id"), declared)
		if !ok || spec.Path == "" {
			return spec, fmt.Errorf("column %q is not declared with a path", declared)
		}
		spec.Root = ""
	} else {
		path, err := proptable.ParsePath(name)
		if err != nil {
			return spec, err
		}
		spec.Path = path
	}
	if spec.Type == "" {
		switch typ {
		case facet.TypeIRI, facet.TypeString, facet.TypeNumber, facet.TypeDate:
			spec.Type = typ
		}
	}
	return spec, nil
}

// propertyTableRequest reads the whole table request off the URL. freeText
// reports whether it carries a typed term, which makes its URL unbounded.
func propertyTableRequest(c *gin.Context) (req proptable.Request, freeText bool, err error) {
	if req.Class, err = sparql.ParseIRI(c.Query("iri")); err != nil {
		return req, false, err
	}
	req.LabelPath = labelPath()
	req.Term = strings.TrimSpace(c.Query("q"))
	req.Max = defaultMaxWorkingSet
	if m, mErr := strconv.Atoi(c.Query("max")); mErr == nil && m > 0 && m < req.Max {
		req.Max = m
	}
	freeText = req.Term != ""

	filter := func(key string, spec column.Spec) {
		if con, active := readConstraint(c, key, spec); active {
			req.Filters = append(req.Filters, con)
			freeText = freeText || isFreeText(con)
		}
	}
	// The entity column shows the label, so that is what its text filter tests.
	filter("f.key", column.Spec{Var: proptable.KeyVar, Path: "(" + req.LabelPath + ")",
		Type: facet.TypeString, Filter: facet.ControlText})
	for i, raw := range c.QueryArray("col") {
		spec, cErr := resolveColumn(c, raw)
		if cErr != nil {
			return req, false, cErr
		}
		req.Columns = append(req.Columns, proptable.Column{Path: spec.Path, Type: spec.Type})
		spec.Var = "c" + strconv.Itoa(i)
		filter("f."+strconv.Itoa(i), spec)
	}
	return req, freeText, nil
}

// propertyTableHandler serves GET /api/property-table/:id — the entities of a
// class with their values for the requested columns, flat (proptable.Table).
func propertyTableHandler(c *gin.Context) {
	req, freeText, err := propertyTableRequest(c)
	if err == nil {
		var query string
		if query, err = req.Query(); err == nil {
			servePropertyTable(c, req, query, !freeText)
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
}

func servePropertyTable(c *gin.Context, req proptable.Request, query string, cacheable bool) {
	lang := queryLang(c)
	preprocessor := prepareQueryInputs(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), cfg.GetTimeout())
	defer cancel()

	res, err := preprocessor.ExecuteQueryWithContext(ctx, query, true, lang, "", sparql.WithTypes())
	if err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"error": err.Error(), "query": res.Query, "endpoint": res.Endpoint})
		return
	}
	table := proptable.Pack(res, len(req.Columns))
	fillOtherLanguages(&table, req.Columns, preprocessor, lang)
	complete := len(table.Keys) < req.Max && len(res.Bindings) < proptable.MaxCells
	total := len(table.Keys)
	if !complete && req.Term == "" && len(req.Filters) == 0 {
		// 0 means the count failed; the loaded number is the best answer left.
		total = max(total, cachedInstanceCount(ctx, preprocessor, c.Param("id"), activeEndpointURL(c),
			req.Class.String(), proptable.KeyVar, "", "", lang))
	}
	if cacheable {
		markCacheable(c)
	} else {
		c.Header("Cache-Control", "no-store")
	}
	c.JSON(http.StatusOK, gin.H{
		"table": table, "total": total, "complete": complete, "icons": res.Icons,
		"query": res.Query, "endpoint": res.Endpoint,
	})
}

// otherLanguageProbe is how many empty cells of a column are looked up before
// deciding whether the column has values in other languages at all. Most empty
// columns have none, and asking for all 20 000 entities of a large class would
// add many seconds to say so.
const otherLanguageProbe = 1000

// fillOtherLanguages gives a cell that is empty because its values are all in
// another language the value a label would get (sparql.Preprocessor.ResolvePath).
func fillOtherLanguages(table *proptable.Table, cols []proptable.Column, p *parser.Preprocessor, lang string) {
	found := make([]map[string]string, len(cols))
	var wg sync.WaitGroup
	for i, col := range cols {
		// Only text is language-tagged; "" is a column whose type is not known yet.
		if col.Type != "" && col.Type != facet.TypeString {
			continue
		}
		iris := table.Empty(i)
		if len(iris) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			found[i] = p.ResolvePath(col.Path, iris[:min(len(iris), otherLanguageProbe)], lang)
			if len(found[i]) > 0 && len(iris) > otherLanguageProbe {
				maps.Copy(found[i], p.ResolvePath(col.Path, iris[otherLanguageProbe:], lang))
			}
		}()
	}
	wg.Wait()
	for i, values := range found {
		table.Fill(i, values)
	}
}

// propertyInfo is one property the column picker offers.
type propertyInfo struct {
	IRI      string `json:"iri"`
	Label    string `json:"label"`
	Subjects int    `json:"subjects"` // entities carrying it
	Links    bool   `json:"links"`    // has non-literal values, so it can be expanded
}

// propertyListHandler serves GET /api/property-table/:id/properties — what the
// column picker lists: the properties of the class's instances or, with ?via=,
// of the entities one hop away. Sampled unless ?full=1.
func propertyListHandler(c *gin.Context) {
	class, err := sparql.ParseIRI(c.Query("iri"))
	var via sparql.IRI
	if err == nil {
		via, err = sparql.ParseOptionalIRI(c.Query("via"))
	}
	if err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	query, err := proptable.PropertiesQuery(class, via, isTruthy(c.Query("full")))
	if err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), cfg.GetTimeout())
	defer cancel()
	res, err := prepareQueryInputs(c).ExecuteQueryWithContext(ctx, query, true, queryLang(c), "")
	if err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"error": err.Error()})
		return
	}
	props := make([]propertyInfo, 0, len(res.Bindings))
	sampled := 0
	for _, b := range res.Bindings {
		p := b["property"]
		if p.Value == "" {
			continue // an aggregate over nothing is one empty row
		}
		subjects, _ := strconv.Atoi(b["subjects"].Value)
		links, _ := strconv.ParseFloat(b["links"].Value, 64)
		props = append(props, propertyInfo{IRI: p.Value, Label: p.DisplayText, Subjects: subjects, Links: links > 0})
		sampled = max(sampled, subjects)
	}
	markCacheable(c)
	c.JSON(http.StatusOK, gin.H{"properties": props, "sampled": sampled})
}

// autoColumnsTimeout bounds the column choice, which the table waits for. Past it
// the page shows its declared columns.
const autoColumnsTimeout = 5 * time.Second

// autoColumn is one chosen column; ID is what ?col= takes.
type autoColumn struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"` // empty for a declared column
}

// propertyColumnsHandler serves GET /api/property-table/:id/columns — the columns
// to start with on a class nobody chose any for (proptable.AutoColumns).
func propertyColumnsHandler(c *gin.Context) {
	fail := func(status int, err error) {
		c.Header("Cache-Control", "no-store")
		c.JSON(status, gin.H{"error": err.Error()})
	}
	class, err := sparql.ParseIRI(c.Query("iri"))
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	query, err := proptable.AutoColumnsQuery(class)
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), min(autoColumnsTimeout, cfg.GetTimeout()))
	defer cancel()
	res, err := prepareQueryInputs(c).ExecuteQueryWithContext(ctx, query, true, queryLang(c), "")
	if err != nil {
		fail(http.StatusOK, err)
		return
	}
	stats := make([]proptable.PropertyStat, 0, len(res.Bindings))
	for _, b := range res.Bindings {
		p := b["property"]
		if _, err := sparql.ParseIRI(p.Value); err != nil {
			continue // an aggregate over nothing, or unusable as a column
		}
		subjects, _ := strconv.Atoi(b["subjects"].Value)
		stats = append(stats, proptable.PropertyStat{IRI: p.Value, Label: p.DisplayText,
			Subjects: subjects, Min: b["min"].Value, Max: b["max"].Value})
	}
	prefixes := cfg.PrefixesFor(activeEndpointURL(c))
	// The page's own identifier column covers every spelling of it at once.
	const identifierVar = "identifier"
	identifiers := map[string]bool{}
	if spec, ok := findColumn(c.Query("src"), c.Param("id"), identifierVar); ok && spec.Path != "" {
		identifiers = alternativeIRIs(cfg.RDF.MagicProperties[identifierVar], prefixes)
	}
	picked, identifier := proptable.AutoColumns(stats, alternativeIRIs(labelPath(), prefixes), identifiers)
	columns := make([]autoColumn, 0, len(picked)+1)
	if identifier {
		columns = append(columns, autoColumn{ID: declaredColumnPrefix + identifierVar})
	}
	for _, p := range picked {
		columns = append(columns, autoColumn{ID: p.IRI, Label: p.Label})
	}
	markCacheable(c)
	c.JSON(http.StatusOK, gin.H{"columns": columns})
}

// alternativeIRIs is the set of properties in a magic property ("a:b|c:d").
func alternativeIRIs(path string, prefixes []config.Prefix) map[string]bool {
	iris := map[string]bool{}
	for _, alt := range strings.Split(path, "|") {
		iris[strings.Trim(config.ExpandCURIE(strings.TrimSpace(alt), prefixes), "<>")] = true
	}
	return iris
}

// propertyValuesHandler serves GET /api/property-table/:id/values — the distinct
// values of one ?col=, for its checkbox filter.
func propertyValuesHandler(c *gin.Context) {
	fail := func(status int, err error) {
		c.Header("Cache-Control", "no-store")
		c.JSON(status, gin.H{"values": []facetValue{}, "error": err.Error()})
	}
	spec, err := resolveColumn(c, c.Query("col"))
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	query, err := facet.BuildFacetValuesQuery(c.Query("iri"), proptable.KeyVar,
		facet.FacetSpec{Var: "value", Path: spec.Path}, facet.DefaultEnumerateLimit)
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), cfg.GetTimeout())
	defer cancel()
	res, err := prepareQueryInputs(c).ExecuteQueryWithContext(ctx, query, true, queryLang(c), "")
	if err != nil {
		fail(http.StatusOK, err)
		return
	}
	writeFacetValues(c, facetValuesFrom(res, "value"))
}
