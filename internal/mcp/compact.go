package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/pdacton/visoto/internal/sparql"
)

// Compact results: tab-separated rows instead of JSON objects that repeat
// every variable name and carry a visoto_link per cell. The chat always gets
// them; an outside client asks with /mcp?format=compact.

type compactCtxKey struct{}

func withCompact(ctx context.Context) context.Context {
	return context.WithValue(ctx, compactCtxKey{}, true)
}

func compact(ctx context.Context) bool {
	on, _ := ctx.Value(compactCtxKey{}).(bool)
	return on
}

// compactTable renders a query result as a header line and one line per row.
func (tc *toolContext) compactTable(res sparql.QueryResult) string {
	var b strings.Builder
	rows := mergeLanguages(res)
	fmt.Fprintf(&b, "%d rows", len(res.Bindings))
	if len(rows) < len(res.Bindings) {
		fmt.Fprintf(&b, ", shown as %d: rows that differ only in language are merged", len(rows))
	}
	fmt.Fprintf(&b, "\n%s\n", strings.Join(res.Vars, "\t"))
	for _, row := range rows {
		for i, v := range res.Vars {
			if i > 0 {
				b.WriteByte('\t')
			}
			cell, bound := row[v]
			switch {
			case !bound:
			case cell.Type == "uri" || cell.Type == "bnode":
				b.WriteString(tc.term(cell, res.Endpoint))
			default:
				b.WriteString(clip(cell.Value, 320))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// mergeLanguages folds rows that repeat one fact per language into one row
// with "Rübe@de | betterave@fr" cells. Three names in four languages each make
// 64 rows of one fact, which crowds everything else out of the result limit.
// A group is left alone when a column has two values in one language: those
// rows say different things.
func mergeLanguages(res sparql.QueryResult) []map[string]sparql.Binding {
	type group struct {
		rows  []map[string]sparql.Binding
		cells map[string][]sparql.Binding // per column, one value per language
		split bool
	}
	var order []*group
	byKey := map[string]*group{}
	for _, row := range res.Bindings {
		var key strings.Builder
		keyed := false
		for _, v := range res.Vars {
			cell, bound := row[v]
			if bound && cell.Lang != "" {
				key.WriteString("\x00@")
				continue
			}
			keyed = keyed || bound
			key.WriteString("\x00" + cell.Type + cell.Value)
		}
		g := byKey[key.String()]
		if g == nil || !keyed {
			g = &group{cells: map[string][]sparql.Binding{}}
			byKey[key.String()] = g
			order = append(order, g)
		}
		g.rows = append(g.rows, row)
		for v, cell := range row {
			if cell.Lang == "" {
				continue
			}
			known := false
			for _, have := range g.cells[v] {
				if have.Lang == cell.Lang {
					known = true
					g.split = g.split || have.Value != cell.Value
				}
			}
			if !known {
				g.cells[v] = append(g.cells[v], cell)
			}
		}
	}
	out := make([]map[string]sparql.Binding, 0, len(order))
	for _, g := range order {
		if g.split || len(g.rows) == 1 {
			out = append(out, g.rows...)
			continue
		}
		row := map[string]sparql.Binding{}
		for v, cell := range g.rows[0] {
			row[v] = cell
		}
		for v, cells := range g.cells {
			if len(cells) < 2 {
				continue
			}
			parts := make([]string, len(cells))
			for i, c := range cells {
				parts[i] = clip(c.Value, 300/len(cells)) + "@" + c.Lang
			}
			row[v] = sparql.Binding{Type: "literal", Value: strings.Join(parts, " | ")}
		}
		out = append(out, row)
	}
	return out
}

// compactResult renders a prepared toolResult the same way, without the links
// and the echoed query. Its rows are maps, so the columns are sorted by name.
func compactResult(r toolResult) *goMcp.CallToolResult {
	var b strings.Builder
	if r.Error != "" {
		b.WriteString(clip(r.Error, 400) + "\n")
	}
	var cols []string
	if len(r.Results) > 0 {
		seen := map[string]bool{}
		for _, row := range r.Results { // a row lacks the variables it leaves unbound
			for k := range row {
				if !seen[k] && !strings.HasSuffix(k, "_visoto_link") {
					cols = append(cols, k)
				}
				seen[k] = true
			}
		}
		sort.Strings(cols)
		b.WriteString(strings.Join(cols, "\t") + "\n")
	}
	for _, row := range r.Results {
		for i, c := range cols {
			if i > 0 {
				b.WriteByte('\t')
			}
			if v, ok := row[c]; ok {
				b.WriteString(clip(fmt.Sprint(v), 300))
			}
		}
		b.WriteByte('\n')
	}
	for _, h := range r.Hints {
		b.WriteString(h + "\n")
	}
	res := goMcp.NewToolResultText(b.String())
	res.IsError = r.Error != ""
	return res
}
