package templates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/pdacton/visoto/internal/icon"
	"github.com/pdacton/visoto/internal/resource"
	"github.com/pdacton/visoto/internal/sparql"
)

// funcMap defines custom template functions available in all templates
var funcMap = template.FuncMap{
	"render":           sparql.Binding.RenderHTML,
	"resourceHref":     sparql.ResourceHref,
	"dict":             makeDict,
	"list":             makeList,
	"resourceIcon":     resource.GetIconForResource,
	"iconNames":        icon.Names,
	"iconTypePriority": icon.TypePriority, // type_priority for the JS icon resolver (visoto-icons.js)
	"classIcon":        classIcon,         // {{ classIcon "schema:Person" }} — sidebar submenu icons
	"toJSON":           toJSON,
	"toJSONRaw":        toJSONRaw,
	"toJSONPretty":     toJSONPretty,
	"firstValue":       firstValue,
	"columnValues":     columnValues,
	"lastPathSegment":  lastPathSegment,
	"groupByValue":     groupByValue,
	"safeURL":          safeURL,
	"currentYear":      currentYear,
	"templateSet":      defaultTemplateSet,
	"columnIconVars":   columnIconVars,
	"columnBadgeVars":  columnBadgeVars,
	"columnGroupVar":   columnGroupVar,
	"concatSeparators": sparql.ConcatSeparators, // GROUP_CONCAT columns the table may split per value
	"contains":         strings.Contains,        // {{ if contains .SearchProvider "graphdb" }}
	"feedbackURL":      func() string { return feedbackURL },
	"chatModels":       func() []ChatModel { return chatModels },
	"inlineMetric":     inlineMetric, // {{ tHTML "k" "with {{.N}} rows" (dict "N" (inlineMetric "rowCount")) }}
}

// inlineMetric is a live count that sits inside a sentence: an htmx span that
// loads /api/metric/<queryID> (a <sparql-async> id of the same template set).
// It returns markup so it can be passed as data to tHTML, which lets each
// translation place the number where its word order needs it.
func inlineMetric(queryID string) template.HTML {
	id := template.HTMLEscapeString(queryID)
	return template.HTML(`<span class="vs-metric-inline" hx-get="/api/metric/` + id +
		`" hx-trigger="load" hx-swap="innerHTML">` +
		`<span class="spinner-border spinner-border-sm text-muted" aria-hidden="true"></span></span>`)
}

// ChatModel is one chat model as the page's model picker sees it: the same
// for every visitor, so cached pages stay shared (AG-36). Which of them a
// visitor may use is decided in the browser (and re-checked by the server).
type ChatModel struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Provider string `json:"provider"` // own keys are stored per provider
	Instance bool   `json:"instance"`
	Premium  bool   `json:"premium"`
	BYO      bool   `json:"byo"`
	Default  bool   `json:"default"`
}

// chatModels feeds the chat's model picker; set once at startup.
var chatModels []ChatModel

// SetChatModels installs the configured chat models. Call before any request
// is served.
func SetChatModels(m []ChatModel) { chatModels = m }

// feedbackURL is the topbar feedback button's GitHub new-issue URL; "" hides
// the button. Set once at startup through SetFeedbackURL.
var feedbackURL string

// SetFeedbackURL installs the feedback_url config value. Only an https URL is
// accepted — it lands in a data attribute the browser opens — anything else
// leaves the button hidden. Call before any request is served.
func SetFeedbackURL(raw string) {
	feedbackURL = ""
	if strings.HasPrefix(raw, "https://") {
		feedbackURL = raw
	}
}

// defaultTemplateSet is the parse-time placeholder for {{ templateSet }}. Load
// overrides it per set with that set's registered name (see Load); the standalone
// partial sets in render_partial.go, which belong to no set, keep this empty
// default. Registering it here is what lets html/template type-check the call at
// parse time even though the real implementation is bound afterwards.
func defaultTemplateSet() string { return "" }

// currentYear returns the current year, so the footer's copyright notice does
// not go stale.
// Usage in templates: {{ currentYear }}
func currentYear() int { return time.Now().Year() }

// safeURL marks an http(s) URL as safe for use in a URL attribute context
// (e.g. an <img src> or <a href>), bypassing html/template's URL sanitizer
// which otherwise blanks values it cannot statically prove are safe.
// Only http:// and https:// URLs are trusted; anything else is dropped so a
// non-URL literal can never smuggle in a javascript: or data: scheme.
func safeURL(raw string) template.URL {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return template.URL(raw)
	}
	return template.URL("")
}

// makeDict creates a map from alternating key-value pairs
// Usage: {{ dict "key1" value1 "key2" value2 }}
func makeDict(values ...interface{}) (map[string]interface{}, error) {
	if len(values)%2 != 0 {
		return nil, fmt.Errorf("dict: odd number of arguments")
	}

	dict := make(map[string]interface{}, len(values)/2)
	for i := 0; i < len(values); i += 2 {
		key, ok := values[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key at position %d is not a string", i)
		}
		dict[key] = values[i+1]
	}
	return dict, nil
}

// makeList collects its arguments into a slice
// Usage: {{ list $query1 $query2 }}
func makeList(values ...interface{}) []interface{} {
	return values
}

// toJSON converts any value to JSON for embedding in script tags
// Returns template.HTML to prevent any escaping
// HTML escaping (< > &) is kept for safety when embedding in <script> tags
// Usage in templates: {{ toJSON . }}
func toJSON(v interface{}) (template.HTML, error) {
	jsonBytes, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return template.HTML(jsonBytes), nil
}

// toJSONRaw converts a value to JSON without HTML-escaping < > &
// Use this when the JSON value will be processed by JS (e.g. passed to encodeURIComponent)
// rather than rendered as HTML, so that URIs in SPARQL queries are preserved literally.
func toJSONRaw(v interface{}) (template.HTML, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	// json.Encoder appends a newline; trim it
	return template.HTML(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// toJSONPretty converts any value to indented JSON for display
// HTML escaping (< > &) is kept for safety when embedding in HTML
// Usage in templates: {{ toJSONPretty . }}
func toJSONPretty(v interface{}) (template.HTML, error) {
	jsonBytes, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return template.HTML(jsonBytes), nil
}

// classIcon returns the icon path for a class IRI or CURIE, falling back to
// defaultClass.svg so a menu row never renders a broken <img>.
func classIcon(iri string) string {
	if path := icon.Resolve(iri, nil); path != "" {
		return path
	}
	return icon.BasePath + "defaultClass.svg"
}

// lastPathSegment returns the last path segment of an IRI:
// the fragment after # takes priority, then the last path segment after /
func lastPathSegment(iri string) string {
	iri = strings.TrimRight(iri, "/")
	if idx := strings.LastIndex(iri, "#"); idx != -1 && idx < len(iri)-1 {
		return iri[idx+1:]
	}
	if idx := strings.LastIndex(iri, "/"); idx != -1 && idx < len(iri)-1 {
		return iri[idx+1:]
	}
	return iri
}

// groupByValue deduplicates SPARQL grid bindings by the "value" field.
// When multiple bindings share the same value, their "property" labels are
// merged into a single comma-separated property Binding so the value is shown
// only once in the datagrid. Insertion order (first occurrence) is preserved.
func groupByValue(bindings []map[string]sparql.Binding) []map[string]sparql.Binding {
	type entry struct {
		propHTMLs []string
		value     sparql.Binding
	}
	seen := make(map[string]*entry)
	order := []string{} // tracks first-seen order by value key

	for _, b := range bindings {
		val := b["value"]
		prop := b["property"]
		key := val.Value
		if e, ok := seen[key]; ok {
			e.propHTMLs = append(e.propHTMLs, string(prop.RenderHTML()))
		} else {
			seen[key] = &entry{propHTMLs: []string{string(prop.RenderHTML())}, value: val}
			order = append(order, key)
		}
	}

	result := make([]map[string]sparql.Binding, 0, len(order))
	for _, key := range order {
		e := seen[key]
		joinedHTML := strings.Join(e.propHTMLs, ", ")
		result = append(result, map[string]sparql.Binding{
			"property": {Type: "html", DisplayText: joinedHTML},
			"value":    e.value,
		})
	}

	// Sort: short values (< 200 chars) first, long values second.
	// SliceStable preserves relative order within each group.
	sort.SliceStable(result, func(i, j int) bool {
		iLong := len(result[i]["value"].Value) >= 200
		jLong := len(result[j]["value"].Value) >= 200
		return !iLong && jLong
	})

	// Mark long entries so the template can apply full-width styling.
	for i, row := range result {
		if len(row["value"].Value) >= 200 {
			result[i]["long"] = sparql.Binding{Type: "literal", DisplayText: "true"}
		}
	}
	return result
}

// firstValue extracts the first value from a QueryResult for a given variable name
// Returns empty string if no bindings exist or variable not found
// Usage: {{ firstValue .QueryResults.pageTitle "title" }}
func firstValue(result sparql.QueryResult, varName string) string {
	if len(result.Bindings) == 0 {
		return ""
	}
	if binding, ok := result.Bindings[0][varName]; ok {
		return binding.Value
	}
	return ""
}

// columnValues extracts every non-empty value of one variable from a QueryResult,
// in row order and de-duplicated, as a plain []string.
//
// It exists so a synchronous <sparql-query> can feed a partial that wants a list
// of IRIs rather than a result object — sparqlGraph's `iris` parameter being the
// case it was written for. firstValue covers the single-value case; this is the
// same idea for a whole column.
//
// Usage: {{ columnValues .QueryResults.dependencies "neighbour" }}
func columnValues(result sparql.QueryResult, varName string) []string {
	values := make([]string, 0, len(result.Bindings))
	seen := make(map[string]struct{}, len(result.Bindings))
	for _, binding := range result.Bindings {
		value := binding[varName].Value
		if value == "" {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	return values
}
