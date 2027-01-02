package app

// Set-scoped index of the async SPARQL declarations embedded in the templates.
//
// <sparql-async> and <sparql-column> elements are inert at render time. They exist
// so an /api fragment handler can look a query up later, when HTMX or a Tabulator
// fetch asks for it by id. That id used to be resolved against a global scan of
// five template directories, first match wins in os.ReadDir order — so two
// templates that happened to reuse an id resolved by filesystem accident, and
// per-query column declarations silently merged across unrelated pages.
//
// The scope is now the template set: one page (or class/instance) template plus
// every layout, partial and referenced component it is parsed with. That is the
// grouping templates.SetFiles describes and multitemplate registers under a single
// render name, so the async namespace is now exactly the Go template namespace of
// the same files — an id only has to be unique within the set that declares it.
// Requests name their set in ?src=, which the frontend attaches from the
// {{ templateSet }} value base.html renders into <head>.
//
// An index is read-only once built. Release mode builds one at startup; debug mode
// installs a fresh one when a template file changes (template_reload.go), which is
// why the pointer, and only the pointer, sits behind asyncIdxMu. It replaced a per-request directory walk that stat'ed all 84 template
// files on every /api call — on the order of 7000 syscalls per page load — with
// two map lookups. The one cost is that editing a query body needs a restart in
// release mode, like every other template edit.

import (
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/pdacton/visoto/internal/column"
	"github.com/pdacton/visoto/internal/parser"
	"github.com/pdacton/visoto/internal/sparql"
	"github.com/pdacton/visoto/internal/templates"
	"github.com/pdacton/visoto/internal/tree"
)

// asyncIndex answers "which query does this id mean, for a request that came
// from this template set".
type asyncIndex struct {
	queries map[string]map[string]string             // set name → query id → query text
	columns map[string]map[string]column.Table       // set name → base query id → declared columns, in document order
	trees   map[string]map[string]parser.TreeQueries // set name → tree id → role queries
}

// asyncIdx is the process-wide index. Non-nil from the start so a lookup before
// initAsyncIndex (a handler test that skips startup) misses cleanly instead of
// panicking — indexing a nil map is legal and yields the zero value.
var (
	asyncIdxMu sync.RWMutex
	asyncIdx   = &asyncIndex{}
)

// currentAsyncIndex returns the installed index.
func currentAsyncIndex() *asyncIndex {
	asyncIdxMu.RLock()
	defer asyncIdxMu.RUnlock()
	return asyncIdx
}

// install makes idx the index every later lookup reads.
func (idx *asyncIndex) install() {
	asyncIdxMu.Lock()
	defer asyncIdxMu.Unlock()
	asyncIdx = idx
}

// fileDecls are one template file's async declarations. Parsed once and reused
// by every set that includes the file: layout/base.html alone is in all of them.
type fileDecls struct {
	async      []parser.ExtractedElement
	sync       []parser.ExtractedElement // <sparql-query>: ids only, so columns can decorate a sync table
	columns    []parser.ExtractedElement
	containers []parser.ExtractedElement
	facets     []parser.ExtractedElement // legacy <sparql-facet>, kept only to reject
	trees      []parser.TreeQueries      // <sparql-tree-queries>: the lazy tree's role queries
}

// initAsyncIndex builds the index from the template sets under templatesDir and
// installs it. It fails — and so fails startup — on any declaration that could
// not be resolved unambiguously at request time, rather than letting a duplicate
// id decide by directory order.
func initAsyncIndex(templatesDir string) error {
	idx, err := buildAsyncIndex(templatesDir)
	if err != nil {
		return err
	}
	idx.install()
	// Sync tables resolve their own declarations while rendering, since no handler
	// builds their params. The templates package cannot reach this index directly
	// (it is built here, in package app), so hand it a lookup.
	templates.SetColumnLookup(findColumns)
	return nil
}

// buildAsyncIndex builds the index without installing it.
func buildAsyncIndex(templatesDir string) (*asyncIndex, error) {
	sets, err := templates.SetFiles(templatesDir)
	if err != nil {
		return nil, fmt.Errorf("template sets: %w", err)
	}

	// The index and the Go template namespace are derived from the same mapping,
	// so validate that mapping once here rather than in a separate startup step.
	if err := templates.ValidateIncludes(sets); err != nil {
		return nil, err
	}

	parsed := make(map[string]fileDecls)
	for _, files := range sets {
		for _, path := range files {
			if _, done := parsed[path]; done {
				continue
			}
			decls, err := parseDecls(path)
			if err != nil {
				return nil, err
			}
			parsed[path] = decls
		}
	}

	idx := &asyncIndex{
		queries: make(map[string]map[string]string, len(sets)),
		columns: make(map[string]map[string]column.Table, len(sets)),
		trees:   make(map[string]map[string]parser.TreeQueries, len(sets)),
	}
	for set, files := range sets {
		queries := make(map[string]string)
		declaredIn := make(map[string]string) // id → file, to name both sides of a clash
		for _, path := range files {
			for _, el := range parsed[path].async {
				if prev, dup := declaredIn[el.ID]; dup {
					return nil, fmt.Errorf("duplicate <sparql-async id=%q> in template set %s: declared in %s and %s",
						el.ID, set, prev, path)
				}
				declaredIn[el.ID] = path
				queries[el.ID] = el.Content
			}
		}

		// Sync <sparql-query> ids are collected so a <sparql-column> may decorate a
		// synchronously-rendered table too — only the ids matter here, the query
		// text is executed by the page pipeline rather than by a fragment handler.
		//
		// Deliberately NOT checked for duplicates the way async ids are: overriding
		// a shared component's query is an established pattern (a page redefining
		// pageHeader.html's pageSubtitle or title for itself, ~67 times across the
		// templates), and the page render already resolves that by last-one-wins.
		syncIDs := make(map[string]bool)
		for _, path := range files {
			for _, el := range parsed[path].sync {
				if el.ID != "" {
					syncIDs[el.ID] = true
				}
			}
			// <sparql-columns for="X" external> declares that the table with id X is
			// rendered from data the Go side supplies rather than from a query
			// declared in the templates — the search results table is the one such
			// case. Without this the for= would name nothing and fail the check
			// below, and that check is worth keeping strict for everything else: a
			// mistyped for= otherwise costs a column its configuration silently.
			for _, el := range parsed[path].containers {
				if _, ok := el.Attributes["external"]; ok && el.Attributes["for"] != "" {
					syncIDs[el.Attributes["for"]] = true
				}
			}
		}

		// Columns are collected after every query in the set is known, so a column
		// may sit in a different file from the query it decorates.
		columns := make(map[string]column.Table)
		for _, path := range files {
			if err := rejectLegacyFacets(path, parsed[path].facets); err != nil {
				return nil, err
			}
			if err := rejectMisplacedColumnAttrs(path, parsed[path].containers); err != nil {
				return nil, err
			}
			for _, el := range parsed[path].columns {
				spec := column.FromAttributes(el.Attributes)
				base := el.Attributes["for"]
				if base == "" {
					// Not a declaration. Extraction reads the raw file as a DOM, so a
					// bare tag name written in prose or a {{/* … */}} comment — which
					// is not an HTML comment and so is not skipped — arrives here with
					// no attributes at all. Documentation is allowed to name the
					// element; configuration without a base query is a genuine mistake.
					if spec.Var != "" {
						return nil, fmt.Errorf(`%s: <sparql-column var=%q> names no base query — give it a for="…" or nest it in <sparql-columns for="…">`,
							path, spec.Var)
					}
					continue
				}
				_, isAsync := queries[base]
				if !isAsync && !syncIDs[base] {
					return nil, fmt.Errorf(`%s: <sparql-column for=%q var=%q> names no <sparql-async> or <sparql-query> in template set %s`,
						path, base, spec.Var, set)
				}
				// An id that names both kinds in one set leaves it undecided which
				// table the declaration decorates. Only worth rejecting when a column
				// actually references it — the collision alone is harmless, and a few
				// ids (outgoing, incoming, instances) exist in both forms in unrelated
				// sets.
				if isAsync && syncIDs[base] {
					return nil, fmt.Errorf(`%s: <sparql-column for=%q var=%q> is ambiguous in template set %s — `+
						`that id names both a <sparql-async> and a <sparql-query>; rename one of them`,
						path, base, spec.Var, set)
				}
				if err := spec.Validate(); err != nil {
					return nil, fmt.Errorf("%s: %w", path, err)
				}
				columns[base] = append(columns[base], spec)
			}
		}

		// Lazy tree declarations. A separate namespace from queries: a tree id and an
		// async id may coincide without ambiguity, since the two are addressed by
		// different routes. (Unlike <sparql-column for=>, which had to reject
		// collisions because a column has to decorate exactly one table.)
		trees := make(map[string]parser.TreeQueries)
		treeDeclaredIn := make(map[string]string)
		for _, path := range files {
			for _, block := range parsed[path].trees {
				if prev, dup := treeDeclaredIn[block.ID]; dup {
					return nil, fmt.Errorf("duplicate <sparql-tree-queries for=%q> in template set %s: declared in %s and %s",
						block.ID, set, prev, path)
				}
				treeDeclaredIn[block.ID] = path
				warnings, err := tree.Validate(block.ID, block.Roles)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", path, err)
				}
				for _, w := range warnings {
					slog.Warn("lazy tree declaration", "file", path, "set", set, "warning", w)
				}
				trees[block.ID] = block
			}
		}

		idx.queries[set] = queries
		if len(columns) > 0 {
			idx.columns[set] = columns
		}
		if len(trees) > 0 {
			idx.trees[set] = trees
		}
	}

	return idx, nil
}

// parseDecls extracts one file's <sparql-async> and column declarations.
// Unlike the scan it replaces, an unparseable file is an error rather than a
// silently skipped one: at startup that is a bug worth stopping for.
func parseDecls(path string) (fileDecls, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return fileDecls{}, fmt.Errorf("read %s: %w", path, err)
	}
	async, err := parser.ExtractAsyncElements(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract async elements: %w", path, err)
	}
	sync, err := parser.ExtractSyncElements(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract sync elements: %w", path, err)
	}
	columns, err := parser.ExtractColumnElements(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract column elements: %w", path, err)
	}
	containers, err := parser.ExtractColumnContainers(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract column containers: %w", path, err)
	}
	facets, err := parser.ExtractFacetElements(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract facet elements: %w", path, err)
	}
	trees, err := parser.ExtractTreeQueries(string(content))
	if err != nil {
		return fileDecls{}, fmt.Errorf("%s: extract tree queries: %w", path, err)
	}
	if err := rejectTemplateActions(path, string(content)); err != nil {
		return fileDecls{}, err
	}
	return fileDecls{async: async, sync: sync, columns: columns, containers: containers, facets: facets, trees: trees}, nil
}

// goTemplateComment matches a {{/* … */}} comment. It is not an HTML comment, so
// the DOM extraction does not skip it, and a tag merely named in one reads as an
// unclosed element whose "body" is the rest of the file.
var goTemplateComment = regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}`)

// rejectTemplateActions fails startup on a Go template action inside a SPARQL
// query body. The body is extracted from the raw file and sent to the endpoint
// verbatim — the template engine never runs over it — so a `{{ t "…" }}` or
// `{{ if }}` there reaches the endpoint as literal text and comes back as a 400
// that the page shows only as an empty card. SPARQL itself has no use for "{{".
//
// The queries are re-extracted with the template comments removed, so prose
// that names a query element inside a comment is not mistaken for one.
func rejectTemplateActions(path, content string) error {
	live := goTemplateComment.ReplaceAllString(content, "")
	// Extraction errors are the caller's to report, from the unmodified file.
	async, _ := parser.ExtractAsyncElements(live)
	sync, _ := parser.ExtractSyncElements(live)
	trees, _ := parser.ExtractTreeQueries(live)
	for _, els := range [][]parser.ExtractedElement{async, sync} {
		for _, el := range els {
			if strings.Contains(el.Content, "{{") {
				return fmt.Errorf(`%s: <%s id=%q> has a Go template action ("{{") in its query body — `+
					`the body is sent to the endpoint verbatim, so compute the value outside the query`,
					path, el.TagName, el.ID)
			}
		}
	}
	for _, tree := range trees {
		for role, query := range tree.Roles {
			if strings.Contains(query, "{{") {
				return fmt.Errorf(`%s: <sparql-tree-queries for=%q> role %q has a Go template action ("{{") in its query body — `+
					`the body is sent to the endpoint verbatim`, path, tree.ID, role)
			}
		}
	}
	return nil
}

// rejectLegacyFacets fails startup on a <sparql-facet> that still carries
// configuration. Nothing reads the element any more, so a missed rename would
// otherwise cost a table its filters with no symptom but their absence. Prose that
// merely names the tag (documentation, a Go comment — which is not an HTML comment
// and so is not skipped by extraction) carries no attributes and is left alone.
func rejectLegacyFacets(path string, els []parser.ExtractedElement) error {
	for _, el := range els {
		if el.Attributes["for"] == "" && el.Attributes["var"] == "" &&
			el.Attributes["path"] == "" && el.Attributes["control"] == "" {
			continue
		}
		return fmt.Errorf(`%s: <sparql-facet var=%q> was replaced by <sparql-column>, which declares the whole column `+
			`(label, tip, rendering, filter) — see docs/templating.md; control= is now filter=`,
			path, el.Attributes["var"])
	}
	return nil
}

// rejectMisplacedColumnAttrs fails startup on a <sparql-columns> container carrying
// attributes that belong on a <sparql-column> child. The two names differ by one
// letter, and the symptom of the typo — a column that simply never appears — reads
// as a data problem rather than a markup one.
func rejectMisplacedColumnAttrs(path string, els []parser.ExtractedElement) error {
	for _, el := range els {
		for _, attr := range []string{"var", "label", "tip", "filter", "type", "path", "root"} {
			if _, ok := el.Attributes[attr]; ok {
				return fmt.Errorf(`%s: <sparql-columns %s=…> carries a column attribute — the container takes only for=, `+
					`the attributes belong on a nested <sparql-column>`, path, attr)
			}
		}
	}
	return nil
}

// findAsyncQuery returns the text of the <sparql-async id=id> element visible to
// template set src — the ?src= the requesting page sent. An id declared by
// another set is not found, which is the whole point: ids are scoped, so the same
// name may mean different queries on different pages.
func findAsyncQuery(src, id string) (string, bool) {
	q, ok := currentAsyncIndex().queries[src][id]
	return q, ok
}

// findTreeQueries returns the lazy tree declaration named by id, as visible to
// template set src. Scoped exactly like findAsyncQuery: an id declared by another
// set is not found.
func findTreeQueries(src, id string) (parser.TreeQueries, bool) {
	block, ok := currentAsyncIndex().trees[src][id]
	return block, ok
}

// findColumns returns the columns declared for a base query id within one
// template set, in document order.
func findColumns(src, baseID string) column.Table {
	return currentAsyncIndex().columns[src][baseID]
}

// queryOptions returns the per-query switches a table result needs — currently
// only whether to resolve rdf:type into resource icons.
//
// This is what gates the type query: with no icon column nothing renders icons,
// so the extra (batched, cached, parallel) round trip would be pure cost. The
// fragment routes pass the folded params value; the working-set route, which
// builds no params, reads the declaration directly.
func queryOptions(iconVars string) []sparql.Option {
	if iconVars == "" {
		return nil
	}
	return []sparql.Option{sparql.WithTypes()}
}

// findColumn returns the single column declared as (baseID, varName), if any.
func findColumn(src, baseID, varName string) (column.Spec, bool) {
	return findColumns(src, baseID).Find(varName)
}

// applyColumnParams folds a table's declared columns into the presentation params
// the sparqlTable fragment takes, so a table that declares its columns does not
// also repeat the same variable names in the partial call.
//
// Every per-column role comes from the declarations and nowhere else — no dict
// param or query-string key is left to lose to. facetFor is derived rather than
// declared: a table is faceted exactly when one of its columns carries a filter.
//
// facetFor turns on the BACKEND filter tier, not filtering as such. Leaving it
// empty does not take a column's funnel away: the frontend falls back to the table
// id to read the declarations, renders every declared control, and filters the
// loaded rows locally. What facetFor adds is the escalation to /api/faceted-table
// and /api/facet-values, which only an incomplete working set needs. That is why
// nothing here is missing for synchronously-rendered tables, which never reach this
// function: their result is embedded whole, so local filtering is already complete.
// See the COLUMN_FOR / FACET_FOR note in static/js/sparql-table.js.
func applyColumnParams(params map[string]any, src, id string) {
	cols := findColumns(src, id)
	if len(cols) == 0 {
		return
	}
	params["iconVars"] = cols.IconVars()
	params["badgeVars"] = cols.BadgeVars()
	params["groupBy"] = cols.GroupVar()
	if cols.Filterable() {
		params["facetFor"] = id
	}
}
