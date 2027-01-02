# Template Authoring Guide

Visoto uses Go's `html/template` package for server-side rendering. When a user visits `/resource?iri=<IRI>`, Visoto selects the best-matching template file, executes all SPARQL queries embedded in that file in parallel, and renders the result as HTML.

Templates are loaded at startup and cached in memory. In debug mode (the default when running locally) new and changed template files are picked up on the next request, and a broken template is reported in the browser until it is fixed. With `GIN_MODE=release`, and for changes to `locales/*.toml` in any mode, **restart the server**.

---

## Page Layout

Every resource page is built from the same fixed shell. The diagram below shows how the layout pieces fit together:

```
┌───────────────────────────────────────────────────────────────────────────────┐
│  Topbar  (text search, dark/light toggle, endpoint switcher, settings menu)   │
├──────────────┬──────────────────────────────────┬─────────────────────────────┤
│              │  Header                          │                             │
│              │  ┌────────────────────────────┐  │                             │
│   Sidebar    │  │ breadcrumb                 │  │      Right sidebar          │
│              │  │ icon · pageTitle (h1)      │  │                             │
│  (menu,      │  │ pageClasses  (rdf:type)    │  │         (chat)              │
│  bookmarks)  │  │ pageSubtitle               │  │                             │
│              │  └────────────────────────────┘  │                             │
│              ├──────────────────────────────────┤                             │
│              │  Page Body                       │                             │
│              │  ┌────────────────────────────┐  │                             │
│              │  │  {{ pageContent }}         │  │                             │
│              │  │  (components + partials)   │  │                             │
│              │  └────────────────────────────┘  │                             │
│              ├──────────────────────────────────┤                             │
│              │  Footer                          │                             │
└──────────────┴──────────────────────────────────┴─────────────────────────────┘
```

As a template author, the areas you control are the **Header blocks** (`pageTitle`, `pageClasses`, `pageSubtitle`, `breadcrumb`, `pageIcon`) and the **Page Body** (`pageContent`). Everything else is rendered by the layout and is not overridden per template.

The `pageHeader` component fills all the header blocks automatically from SPARQL queries — include it and you only need to write `pageContent`.

### Page Body: components and partials

Inside `pageContent`, you compose the page from components (which carry their own SPARQL queries) and partials (which display data you pass in):

```
{{ define "pageContent" }}
│
├── {{ template "literals" . }}              ← component: all literal properties
│
├── <sparql-query id="myQuery"> ... </sparql-query>   ← inline query
│
├── {{ template "sparqlTable" (dict         ← partial: tabular display
│       "result" .QueryResults.myQuery
│       "id"     "myQuery"
│       "title"  "My Data") }}
│
├── {{ template "sparqlTree" (dict          ← partial: hierarchy tree
│       "result" .QueryResults.hierarchy
│       "id"     "hierarchy") }}
│
└── {{ template "relationships" (dict "page" .) }}         ← component: outgoing + incoming links
{{ end }}
```

**Components** (`literals`, `pageHeader`) — pass `.` (full context), `relationships` takes `(dict "page" .)`; all three issue their own SPARQL queries internally.

**Partials** (`sparqlTable`, `sparqlAsyncTable`, `propertyTable`, `sparqlCube`, `sparqlGrid`, `sparqlTree`, `sparqlLazyTree`, `sparqlFlow`, `sparqlGraph`, `schemaGraph`, `sparqlMetric`) — pass `(dict ...)` with the query result and display options.

### Card layout: Tabler `row-cards` {#card-layout}

Cards are laid out with Tabler's card grid, and **nothing else sets card spacing**:

- Put every card directly in a column of a `<div class="row row-deck row-cards">`.
  `row-cards` supplies the gutter between cards (1rem, 0.5rem on phones) in both
  directions; `row-deck` gives side-by-side cards the height of the tallest.
- A card or partial call never sits inside a margin wrapper (`<div class="mb-3">`),
  and partials render their card without an outer margin.
- Stack as many card rows as the page needs; each row is one line of cards.
  A `.row-cards ~ .row-cards` rule in `tabler_overrides.css` keeps the gutter
  between stacked rows.
- One card per column. `row-deck` makes a column a flex row, so two cards in one
  column sit side by side; a `{{ range }}` of cards ranges over the columns.
- A column whose card hides itself (a map without geometry, an empty blank-node
  tree) collapses with it, gutter and all.
- Non-card content between card rows (a bar of link buttons) goes in a row of its
  own, `<div class="row row-cards"><div class="col-12">…</div></div>`, so the
  gutter spaces it too.
- The `literals`, `relationships`, `dblp*List` and `rico*` components emit their own
  rows: call them at the top level of `pageContent`, not inside a column.

```html
<div class="row row-deck row-cards">
  <div class="col-lg-6">
    {{ template "sparqlTable" (dict "result" .QueryResults.parts "id" "parts" "title" "Parts") }}
  </div>
  <div class="col-lg-6">
    {{ template "sparqlTable" (dict "result" .QueryResults.links "id" "links" "title" "Links") }}
  </div>
</div>
```

A split layout (`row row-cards vs-split`) is the one exception to "cards in a
column": its main column (`vs-split-main`) is a container holding card rows of its
own.

---

## Directory Layout

```
templates/
  layout/      — the fundamental page structure (base, header, footer, sidebar)
  pages/       — static page templates (home, search, monitoring, …)
  partials/    — reusable display components; called with {{ template "name" (dict ...) }}
  components/  — reusable query+display bundles; called with {{ template "name" . }}
  classes/     — one file per RDF class type, for rendering the class node itself
  instances/   — one file per RDF instance type, for rendering instances of a class
```

**Partials vs. components:**
- **Partials** (`templates/partials/`) require you to pass data explicitly via `dict`. They have no embedded SPARQL queries.
- **Components** (`templates/components/`) contain their own `<sparql-query>` blocks and accept the full `.` context. Their queries are auto-discovered and executed alongside the page's own queries.

---

## Template Resolution {#template-resolution}

When a request arrives for IRI `X`, Visoto does the following:

1. Compute the **short (prefixed) IRI** from `X` using the configured `rdf.prefixes` (e.g., `http://www.w3.org/2004/02/skos/core#Concept` → `skos:Concept`).
2. **URL-encode** both the full IRI and the short IRI using Go's `url.QueryEscape` (`:` → `%3A`, `/` → `%2F`, `#` → `%23`).
3. Look for `templates/classes/<short-IRI-encoded>.html` — use it if found.
4. Look for `templates/classes/<full-IRI-encoded>.html` — use it if found.
5. Look for `templates/instances/<short-IRI-encoded>.html` — use it if found.
6. Look for `templates/instances/<full-IRI-encoded>.html` — use it if found.
7. Issue a SPARQL query for all `rdf:type` values of `X`. Sort the types by `rdf.type_priority` (configured types first, then the rest). For each type (short then full IRI form), look for a match in `templates/instances/`.
8. Detect what `X` is **used as**, with three concurrent ASKs. First match wins:
   - **class** (`rdfs:Class`/`owl:Class` among its types, `rdfs:subClassOf` triples, or instances): `templates/classes/default.html`;
   - **property** (`X` appears in predicate position): `templates/instances/rdf%3AProperty.html`;
   - **named graph** (`GRAPH <X>` holds triples): `templates/instances/sd%3ANamedGraph.html`;
   - otherwise `templates/instances/default.html`.

   This step is what gives undeclared properties and untyped graph IRIs their page. A typed `rdf:Property` already reaches the same template in step 7. A declared but unused `owl:ObjectProperty` has no usage to detect, so it gets the instance default.
9. Hard fallback: `templates/pages/resource.html`.

The first match wins. See [configuration.md](configuration.md) for how `rdf.prefixes` and `rdf.type_priority` are configured.

---

## Filename Convention

To create a template for an RDF type, URL-encode the prefixed IRI of that type and append `.html`.

| RDF type (prefixed) | Folder | Filename |
|---|---|---|
| `skos:Concept` | `instances/` | `skos%3AConcept.html` |
| `dcat:Dataset` | `instances/` | `dcat%3ADataset.html` |
| `owl:Class` | `classes/` | `owl%3AClass.html` |
| `schema:Person` | `instances/` | `schema%3APerson.html` |

For types not in the prefix table, encode the full IRI:

| Full IRI | Filename |
|---|---|
| `http://purl.org/dc/dcmitype/Collection` | `http%3A%2F%2Fpurl.org%2Fdc%2Fdcmitype%2FCollection.html` |

A type that a declared prefix covers must use the prefixed form, and one type gets one file per folder: `TestTemplateFilenamesFollowConvention` fails on a full-IRI filename a prefix could shorten, on an undeclared prefix, and on two files naming the same type.

**Shell helper:**
```sh
python3 -c "import urllib.parse; print(urllib.parse.quote('skos:Concept', safe=''))"
# → skos%3AConcept
```

> Note: Go's `url.QueryEscape` encodes space as `+` (not `%20`). IRIs should not contain spaces, but if yours does, use `+` in the filename.

**Class vs. instance:** Put the file in `templates/classes/` if the template renders the class node itself (i.e., `X` is the class `skos:Concept`). Put it in `templates/instances/` if the template renders individual resources that *have* this type (i.e., `X` is an instance of `skos:Concept`).

---

## Template Data Model

Every template receives a `TemplateData` value as `.`:

| Field | Type | Description |
|---|---|---|
| `.ResourceIRI` | `string` | Full IRI of the resource being rendered. |
| `.ShortIRI` | `string` | Prefixed IRI (e.g., `skos:Concept`). Empty if no prefix matched. |
| `.TemplateName` | `string` | Relative path of the selected template (e.g., `instances/skos%3AConcept.html`). Useful for debugging. |
| `.QueryResults` | `map[string]QueryResult` | Results of all `<sparql-query>` elements, keyed by their `id` attribute. |
| `.SparqlEndpoints` | `[]SparqlEndpoint` | All configured named endpoints (for building custom endpoint UI if needed). |
| `.EndpointTag` | `string` | The `tag` value of the currently selected endpoint. Empty if not set. |
| `.SearchProvider` | `string` | The `search_provider` value of the currently selected endpoint. Any value containing `"graphdb"` identifies a GraphDB store (`{{ if contains .SearchProvider "graphdb" }}`), so a page can pick an engine-specific query — see `pages/namedGraphs.html`. |

### `QueryResult` fields

Accessed as `.QueryResults.<id>`:

| Field | Type | Description |
|---|---|---|
| `.Vars` | `[]string` | Variable names from the SPARQL SELECT (column names). |
| `.Bindings` | `[]map[string]Binding` | Rows of results. Each row is a map from variable name to `Binding`. |
| `.Error` | `string` | Non-empty if the query failed. |
| `.Query` | `string` | The SPARQL query that was executed (after IRI substitution). Useful for debugging. |
| `.Endpoint` | `string` | The endpoint URL that was queried. |

### `Binding` fields

| Field | Type | Description |
|---|---|---|
| `.Value` | `string` | Raw value (IRI or literal string). |
| `.Type` | `string` | `"uri"`, `"literal"`, `"bnode"`, or `"html"`. |
| `.DisplayText` | `string` | Human-readable label. For URIs, this may be a resolved label; otherwise same as `.Value`. |
| `.Datatype` | `string` | A literal's datatype IRI; empty for IRIs, blank nodes and plain literals. |
| `.Lang` | `string` | A literal's language tag; empty otherwise. |

Use the `render` function to output a `Binding` as HTML — it renders URIs as clickable links and literals as plain text.

---

## Embedding SPARQL Queries

SPARQL queries are embedded in template files using `<sparql-query>` custom elements:

```html
<sparql-query id="members" class="d-none">
  SELECT ?member WHERE { ?? schema:member ?member . }
</sparql-query>
```

**Rules:**
- The `id` attribute is the key under which results are stored: `.QueryResults.members`.
- Don't write a title or subtitle query. The page title is `.Title` and the subtitle
  is `.Subtitle`: the resource's single best `label` / `description` magic property
  value, resolved by the server (see [Page title and subtitle](#page-title-and-subtitle)).
- `??` is replaced with the current resource IRI (wrapped in `<...>`) before execution.
- All prefix declarations from `rdf.prefixes` are prepended to the query automatically.
- `class="d-none"` hides the element from browser display (Bootstrap utility class).
- All queries in a template are executed **in parallel** before rendering. Queries cannot depend on each other's results.

**Special tokens:**
- `visoto:dispLang` — substituted with the display language as a string literal (e.g. `"de"`): the `site-lang` cookie on pages, `?lang=` on `/api/*`. Use in FILTER clauses for multilingual data:
  ```sparql
  FILTER (langMatches(lang(?label), visoto:dispLang) || langMatches(lang(?label), "en") || !langMatches(lang(?label), "*"))
  ```
  Write the untagged fallback as `!langMatches(lang(?x), "*")`, **not** `lang(?x) = ""`. The two mean the same, but on QLever an `OPTIONAL { … FILTER (… || lang(?x) = "") }` is evaluated against every label in the dataset before the join: a 5-concept tree level took 3.3 s instead of 0.4 s on the opendata.swiss ABN endpoint. `langMatches` is also slightly broader: `"de"` matches `de-CH`.
- **Magic properties** — any other `visoto:<key>` token is expanded to the property path configured under `[rdf.magic_properties]` in `visoto.config`, wrapped in parentheses. With
  ```toml
  [rdf.magic_properties]
  description = "rdfs:comment|schema:description|dct:description|dc:description"
  ```
  the query `?? visoto:description ?description` becomes `?? (rdfs:comment|schema:description|dct:description|dc:description) ?description`. Because the parentheses are added automatically, the token can be used anywhere a property path is valid, including inside longer paths (`visoto:description/rdfs:label`). Prefixes used inside the expansion are declared automatically. The key `dispLang` is reserved.

**Async queries (HTMX):** For heavy aggregate queries (e.g., counts), use `<sparql-async>` instead of `<sparql-query>`. The count is loaded after the page renders via HTMX. Pair with the `sparqlMetric` partial:
```html
<sparql-async id="count" class="d-none">
  SELECT (COUNT(?x) AS ?count) WHERE { ?x a ?? . }
</sparql-async>

{{ template "sparqlMetric" (dict "queryId" "count" "title" "Instances" "icon" "list") }}
```

### Async query scope

A `<sparql-async>` id is **scoped to its template set** — the page (or class/instance)
template plus the layouts, partials and referenced components it is parsed with, which
is the same grouping that decides which `{{ define }}` names a template can see. Two
pages may therefore both declare `id="count"` without interfering; within one set an id
must be unique.

The set name is the page's directory and filename (`pages/plazi.html`,
`classes/cube%3ACube.html`). It is available in templates as `{{ templateSet }}`,
rendered into `<head>` by `base.html`, and every `/api` fragment request sends it back
as `?src=`. Nothing has to be wired up by hand: HTMX requests pick it up from a
`htmx:configRequest` hook in `static/js/api-url.js`, and the table's own `fetch()`es
read it through `activeTemplateSet()`.

Two consequences worth knowing:

- A query declared in a **layout** (`layout/base.html`) belongs to every set, so it is
  reachable from any page — that is how the resource "Data" view works everywhere.
- **Renaming a template file changes its set name**, and therefore the URLs of its async
  requests. Cached fragment responses under the old name become unreachable; purge the
  cache after such a rename.

The index is built at startup and, in debug mode, rebuilt when a template file changes;
in release mode, adding, renaming or editing a `<sparql-async>` body needs a server
restart. Startup (or the reload) fails outright on a duplicate id within a set, on a
`<sparql-column>` naming no query in its set, on a malformed column declaration (an
unknown `filter` or `type`), on a leftover `<sparql-facet>` (the element
`<sparql-column>` replaced), and on a `{{ template "…" }}` the set does not parse.

Note that extraction reads the template file as HTML, and a Go template comment
(`{{/* … */}}`) is *not* an HTML comment. Writing `<sparql-column for="x" var="y">` inside
one declares a real column. Naming the elements without angle brackets in such comments
avoids it; a bare `<sparql-column>` with no attributes is recognised as prose and ignored.

---

## Available Template Functions

| Function | Description | Example |
|---|---|---|
| `render` | Renders a `Binding` as HTML: URI → clickable link, literal → text. | `{{ render (index $row "label") }}` |
| `dict` | Builds a map for passing named parameters to partials. | `{{ template "sparqlTable" (dict "result" .QueryResults.foo "id" "foo") }}` |
| `resourceIcon` | Returns the icon name for the current resource. | `{{ resourceIcon . }}` |
| `iconNames` | Returns a map of all available icon names. | `{{ iconNames \| toJSON }}` |
| `toJSON` | Serializes a value to HTML-safe JSON (for `<script>` tags). | `{{ toJSON .QueryResults.foo }}` |
| `toJSONRaw` | Same as `toJSON` but without HTML-escaping `<`, `>`, `&`. Use when the JSON is passed to `encodeURIComponent`. | `{{ toJSONRaw $query }}` |
| `toJSONPretty` | Indented JSON for display. | `{{ toJSONPretty . }}` |
| `firstValue` | Returns the first `.Value` for a given variable from a `QueryResult`. Returns `""` if no results. | `{{ firstValue .QueryResults.stats "count" }}` |
| `lastPathSegment` | Returns the fragment after `#`, or the last `/`-separated segment of an IRI. | `{{ lastPathSegment .ResourceIRI }}` |
| `groupByValue` | Deduplicates bindings by `value`, merging `property` labels. Used internally by the `literals` component. | `{{ groupByValue $bindings }}` |
| `t` | Translated UI string for the page's language. See [UI strings](#ui-strings). | `{{ t "table.download" }}` |
| `tHTML` | Same as `t`, but the message may contain inline markup (a link inside a sentence). | `{{ tHTML "chat.ownAi" }}` |
| `tn` | Plural form of a message, with `{{.Count}}` pre-seeded. | `{{ tn "table.rowCount" $n }}` |
| `siteLang` | The active language code (`""` for the no-language choice). | `<html lang="{{ siteLang }}">` |
| `siteLanguages` | The language picker's options (`Code`, `Label`, `Selected`), from `[[application.languages]]` — not from a catalog. | `{{ range siteLanguages }}…{{ end }}` |
| `jsStrings` | The `js.*` catalog subset, for the JSON island `static/js` reads. | `{{ toJSON jsStrings }}` |

All content rendered by `render` and `firstValue` is already HTML-safe — no need to add `| safeHTML`.

---

## UI strings {#ui-strings}

**Never write user-visible English directly in a template.** Every label, heading,
button, placeholder, `alt` and `title` goes through the message catalog:

```html
<h3 class="card-title">{{ t "card.attributes" }}</h3>
<input placeholder="{{ t "topbar.search" }}">
{{ template "sparqlTable" (dict "result" $r "title" (t "card.instances")) }}
```

`locales/en.toml` is the source catalog — it defines which keys exist. The other
`locales/<code>.toml` files translate it, key by key, and anything they omit
falls back to the English text, so a locale that is behind renders English for
the gaps rather than blanks or raw keys.

### Adding a string

1. Add the key to `locales/en.toml` with the English text. Keys are **quoted and
   flat** (`"card.attributes" = "Attributes"`) — an unquoted dotted key would be
   read by TOML as a nested table.
2. Reference it with `{{ t "key" }}`.
3. Optionally translate it in `de/fr/it/rm.toml`. Skipping this is fine.

Namespaces in use: `topbar.*`, `nav.*`, `card.*` (table/card headings), `table.*`,
`view.*`, `header.*`, `footer.*`, `chat.*`, `upload.*`, `graphs.*`, `query.*`,
`page.<name>.*` (copy belonging to one page), `type.*` (copy on a class/instance
template) and `js.*`.

`go test ./internal/i18n/` fails on a key used but not defined, a key defined but
never used, and a translation defining a key the base catalog does not have — so
a rename that misses one side is caught before it reaches the UI.

### Strings containing markup

Use `tHTML` when the message deliberately holds inline markup, so a translator
can move the link inside the sentence instead of reassembling fragments:

```toml
"chat.ownAi" = "Prefer your own AI? <a href=\"/connectmcp.html\">Connect Visoto as an MCP server</a>"
```

Reserve it for that case: catalog content is trusted and not escaped, so routing
ordinary strings through `tHTML` would quietly disable escaping. Note also that
`<i data-lucide=...>` icons stay in the template, never in the message.

### Strings used by JavaScript

Keys under `js.` are serialized into a JSON island in `<head>` and read through
`window.vsT` (see `static/js/i18n.js`):

```js
btn.textContent = vsT('js.table.searchAll', 'Search all');
msg = vsTf('js.table.showingOf', 'Showing {n} of {total}', { n: a, total: b });
```

Always pass the English text as the second argument: it keeps the call site
readable and means a missing key degrades to correct English. `vsTf` substitutes
`{named}` placeholders, which a translation is free to reorder.

### How it works

Template functions bind at parse time, so `t` has to know its language before
anything renders. `internal/templates` parses each page's file set **once**, then
clones it per configured language and overrides only the i18n functions on each
clone (`internal/i18n.Catalogs.FuncMap`). Handlers pick the variant by name via
`templates.Name(lang, "pages/home.html")` — which is why every `c.HTML` call goes
through `renderName`. Adding a language costs clones, not parses.

---

## Available Partial Templates

Partials are called with `{{ template "<name>" (dict ...) }}`. They render a card with a title, optional icon, and content.

### `sparqlTable`

Tabular display powered by Tabulator.js. Supports search, sorting, CSV/JSON/XLSX export, and an "Execute on endpoint" link.

| Parameter | Type | Required | Description |
|---|---|---|---|
| `result` | `QueryResult` | yes | The query result to display. |
| `id` | `string` | yes | Unique identifier for the table element. |
| `title` | `string` | no | Card heading. |
| `icon` | `string` | no | Lucide icon name (e.g., `"list"`, `"users"`). |
| `collapsed` | `bool` | no | Start collapsed. Auto-collapses if the result is empty. |

Row icons and badges are not parameters — declare them with `icon` / `badge` on a
`<sparql-column>`, which works for a sync `<sparql-query>` id as well as an async one.

```html
{{ template "sparqlTable" (dict
  "result" .QueryResults.instances
  "id" "instances"
  "title" "Instances"
  "icon" "list"
) }}
```

### `sparqlCube`

The observations of a `cube:Cube` as a table — one row per observation, one column
per dimension. Unlike every other partial it takes no `result`: cube observations
carry per-cube dimension predicates, so the column set cannot be written in a
template. `/api/cube-table/:id` reads the cube's SHACL observation constraint,
generates a wide query with one `OPTIONAL` per dimension, and renders it through
`sparqlTable`.

```
{{ template "sparqlCube" (dict "id" "cubeData" "iri" .ResourceIRI
                               "title" (t "card.data" "Data") "icon" "table") }}
```

Parameters: `id`, `iri` (the cube, usually `.ResourceIRI`), `title`, `icon`.

Bounded in `app/cube_table.go` to 15 columns (ordered by `sh:order`) and
1000 observations, loaded once and paged locally — cubes range from 5 to 288
dimensions, and the largest observation set holds over 700,000 rows. Loads lazily
over HTMX, so a page carrying it pays nothing until the fragment arrives.

### `sparqlGrid`

Two-column property/value datagrid. Best for displaying an attribute list (literal properties).

Parameters: `result`, `id`, `title`, `icon`, `collapsed`.

### `sparqlTree`

Hierarchical tree display powered by Wunderbaum. The SPARQL result **must** have `?node` and `?parent` columns. An optional `?code` column is shown alongside the label.

| Parameter | Type | Default | Description |
|---|---|---|---|
| `result` | `QueryResult` | required | Must have `?node` and `?parent` columns. |
| `id` | `string` | required | Unique identifier. |
| `title` | `string` | — | Card heading. |
| `treeExpanded` | `bool` | `true` | Whether all nodes start expanded. |
| `ResourceIRI` | `string` | — | IRI of the node to scroll to and highlight on load. |

The whole hierarchy is fetched by one query and embedded in the page, so this is
right for a **bounded** hierarchy and wrong for a large one. Above a few thousand
nodes use [`sparqlLazyTree`](#sparqllazytree) instead.

### `sparqlLazyTree` {#sparqllazytree}

The same Wunderbaum tree, loading **one level at a time** from
`/api/lazy-tree/:id/:role`. The page carries no node payload at all, so its size is
independent of the hierarchy's, and cost scales with what the user expands rather
than with what exists.

**Choosing between the two**

| | `sparqlTree` | `sparqlLazyTree` |
|---|---|---|
| Hierarchy size | up to a few thousand nodes | unbounded |
| Query | one, synchronous, blocks first paint | one per level, after paint |
| Page weight | grows with the hierarchy | constant (~230 bytes) |
| Filtering | complete, local | local below the search threshold, server search above |
| Declaration | pass a `QueryResult` | declare role queries |

A 24,726-concept scheme is ~6 MB of JSON eagerly, and 230 bytes lazily.

**Declaring the queries.** The result does not exist at render time, so the queries
are declared rather than passed in — one `<sparql-tree-query>` per role inside a
`<sparql-tree-queries for="...">` container:

```html
<sparql-tree-queries for="conceptTree">
  <sparql-tree-query role="roots">
    SELECT ?node ?label ?hasChildren WHERE {
      ?node skos:inScheme ?? ; skos:prefLabel ?label .
      FILTER NOT EXISTS { ?node skos:broader ?p . ?p skos:inScheme ?? . }
      BIND (EXISTS { ?c skos:broader ?node } AS ?hasChildren)
    } ORDER BY ?label
  </sparql-tree-query>
  <sparql-tree-query role="children">
    SELECT ?node ?label ?hasChildren WHERE {
      ?node skos:broader ?parent ; skos:prefLabel ?label .
      BIND (EXISTS { ?c skos:broader ?node } AS ?hasChildren)
    } ORDER BY ?label
  </sparql-tree-query>
  <sparql-tree-query role="parents">
    SELECT ?node ?parent WHERE { ?node skos:broader ?parent }
  </sparql-tree-query>
</sparql-tree-queries>

{{ template "sparqlLazyTree" (dict
      "queryId" "conceptTree"
      "iri"     .ResourceIRI
      "title"   (t "card.concepts" "Concepts")
      "icon"    "list-tree") }}
```

| Role | Required | Purpose |
|---|---|---|
| `roots` | ✔ | The top level. Binds nothing. |
| `children` | ✔ | One level below `?parent`, which the **server** binds. |
| `parents` | — | ONE upward step, applied repeatedly to walk to the roots. Needed for focus and for hierarchical search hits. |
| `search` | — | Hits anywhere in the hierarchy, matching `?__token__`. |
| `node-data` | — | Extra bindings for a batch of visible nodes. |

**Reserved variables.** `?node` (every role), `?parent` (children) and `?__token__`
(search) are bound by the server with a prepended `VALUES` clause. Leave them
**free** — a role query that binds one itself is rejected at startup, because the
`VALUES` would then intersect with it rather than parameterise it, silently
returning the wrong level.

`??` is the page's resource IRI, as everywhere else.

| Parameter | Type | Default | Description |
|---|---|---|---|
| `queryId` | `string` | required | Matches `<sparql-tree-queries for="…">`. |
| `iri` | `string` | — | Page resource IRI, substituted for `??`. |
| `title` / `icon` | `string` | — | Card heading and Lucide icon. |
| `collapsed` | `bool` | `false` | Card starts collapsed. |
| `ResourceIRI` | `string` | — | Node to expand to and focus. Needs a `parents` role. |
| `limit` | `int` | 500 / 10000 | Per-level page size or hard cap; see below. |
| `minSearchLength` | `int` | `3` | Below this, only loaded nodes are filtered. |
| `flatSearch` | `bool` | `false` | Show search hits as a flat list. |
| `flatSearchToggle` | `bool` | `false` | Offer the hierarchical/flat switch. |
| `placeholder` | `string` | — | Search box placeholder. |
| `restoreState` | `bool` | `true` | Restore expanded branches across navigation. |
| `breadcrumb` | `bool` | `false` | Render the ancestor breadcrumb above the tree. |

**Limit modes.** With an `ORDER BY` in the level query the limit is a **page size**
and "load more" is offered; without one, row order is arbitrary, so it is a **hard
cap** and the tree reports "showing N of many" instead.

> **Ordering trap.** Labels are resolved in a *second* batch query after the level
> query returns. So `ORDER BY ?label` **without projecting `?label`** sorts by
> whatever the endpoint has (usually the IRI), takes that page of rows, and only
> then relabels them — silently the wrong nodes, in an order that looks arbitrary.
> **When you use a limit with an `ORDER BY`, bind the variable you order by in the
> query.** Startup logs a warning otherwise. It need not be projected — and a pure
> sort key (an archival position) should not be, since every projected extra
> variable becomes a treegrid column.

**Scoping roots to the scheme.** A root is a node with no parent *inside the
hierarchy you are showing*, which is not the same as a node with no parent at all: a
scheme that extends another (CH-ISCO-19 extends ISCO) gives every one of its
concepts a `skos:broader`, so `FILTER NOT EXISTS { ?node skos:broader ?p }` returns
an empty tree. Constrain the parent to the scheme, as in the example above.

**No height parameter.** The tree takes a fixed working height (600px, matching
the cap the eager tree grows to) rather than sizing to content — a lazy tree knows
only one level at first paint, so a content-sized box would resize under the cursor
as levels load. To size it yourself, wrap it in a sized element and add the class
`vs-lazy-tree-fill`.

### `sparqlFlow`

Flowchart of `?from ?predicate ?to` rows, drawn with [Pele](https://github.com/obsidianmd/pele)
(loaded from the CDN by `static/js/sparql-flow.js`). Accepts `direction` (`"LR"`, `"TD"`,
`"RL"` or `"BT"`), `extraField`, and a `config` for node shapes and classes (see the
partial's header). Layout is Pele's own; there is no ELK. Nodes link to their resource
page, and colours follow the light/dark theme unless a `classDef` fixes them. Give
`classDef` font sizes in `px`: Pele ignores `pt` when it sizes a node.

### `propertyTable`

The instances of a class with **properties as columns**. There is no query to write:
the template seeds a property list, the server generates the SPARQL
(`internal/proptable`), and the user adds or removes columns from the card menu
(*Add/remove columns*), including properties of directly linked entities. The choice
is kept in the browser per endpoint, class and table id.

Prefer it over `sparqlAsyncTable` for a plain list of instances. Keep
`sparqlAsyncTable` when a column is computed — an aggregate, a `BIND`, a value picked
by a sibling triple — or when the rows are not the instances of one class: no
property path expresses those.

| Parameter | Type | Default | Description |
|---|---|---|---|
| `id` | `string` | required | Table id; names the `<sparql-columns for>` block with the seed columns. |
| `iri` | `string` | required | The class. |
| `title` / `icon` | `string` | — | Card heading and Lucide icon. |
| `keyLabel` | `string` | `"Name"` | Header of the first column, which shows each entity's label and icon. |
| `max` | `int` | `20000` | Entities loaded at most. An endpoint can set a lower cap (`property_table_rows` in `visoto.config`). |
| `autoColumns` | `bool` | `false` | Choose the columns to start with from the data (below). |

```html
<sparql-columns for="people" external>
  <sparql-column var="gender" label="Gender" path="schema:gender"></sparql-column>
  <sparql-column var="city"   label="City" path="schema:address/schema:addressLocality"></sparql-column>
</sparql-columns>
{{ template "propertyTable" (dict "id" "people" "iri" .ResourceIRI "title" "People" "icon" "users") }}
```

`external` tells the startup check that no `<sparql-async>` carries the id. Every
column needs a `path`; `label`, `tip`, `type`, `filter` and `width` work as
[below](#declaring-columns), in declaration order, and every column gets a filter.
The other attributes have no effect here.

- **`autoColumns`** suits a page that serves any class. Up to 8 columns are chosen from
  a sample of 1000 entities: an identifier property if the class has one, then the
  most used properties. Left out are names, `rdf:type`, blank nodes, properties on
  fewer than half of the entities or with the same value everywhere, and more than two
  dates. The declared columns only show when the choice fails or takes over 5
  seconds; the column picker does not offer them.
- **Several values share a cell.** The endpoint returns flat rows and the browser
  groups them. Sorting or grouping by a multi-valued column ungroups that column, one
  row per value; sorting by another column groups it again.
- **Another language beats an empty cell.** Values show in the page language or
  untagged. An entity with neither gets its one best value in another language, ranked
  like a label. A column whose first 1000 empty cells have none is left as it is.
- **An empty default column is hidden** when the whole class is loaded and the user has
  not changed the columns, so a generic seed list does not clutter a class.
- **Filters and search combine.** Column filters are ANDed, the search box is an OR
  over the label and every column shown. While the class is loaded whole
  they run in the browser; above `max` the server applies them over the full class
  (the search box on Enter).

### `sparqlAsyncTable`

A `sparqlTable` that is fetched **after** the page renders, so a slow or large query
never blocks first paint. Renders a skeleton placeholder that HTMX swaps with a full
table fragment from `/api/async-table/:queryId`.

Unlike the other partials, the query is not passed in as a result — it is declared
separately in a `<sparql-async id="...">` element on the same page, and executed only
when the placeholder is triggered.

| Parameter | Type | Default | Description |
|---|---|---|---|
| `queryId` | `string` | required | Must match the `id` of a `<sparql-async>` element. |
| `iri` | `string` | — | Resource IRI, substituted for `??` in the query. |
| `title` / `icon` | `string` | — | Card heading and Lucide icon. |
| `collapsed` | `bool` | `false` | Start the loaded card collapsed. |
| `trigger` | `string` | `"load"` | HTMX trigger. Pass a custom event (e.g. `"showData"`) to defer until the view is first revealed. |
| `searchProp` | `string` | — | Name property used by the working-set "Search all" rebuild: a full IRI or, preferably, a CURIE (`schema:name`), which expands with the active endpoint's prefixes. |
| `max` | `int` | `20000` | Working-set row cap for large classes. |

Per-column behaviour has no dict-param shorthand — declare row icons, badges and the
initial grouping with `icon` / `badge` / `group` on a `<sparql-column>`. The params
above are table-wide settings only.

```html
<sparql-async id="myTable" class="d-none">
  SELECT ?s ?p WHERE { ?s a ?? ; ?p ?o }
</sparql-async>

{{ template "sparqlAsyncTable" (dict
  "queryId" "myTable"
  "iri"     .ResourceIRI
  "title"   "Instances"
  "icon"    "database"
) }}
```

**Working-set mode is auto-detected.** A class-instance query whose class exceeds the
size threshold is rendered as a bounded fetch with all-local interaction and a "Search
all" server rebuild; everything else renders inline. Authors do not choose the mode.

### Declaring columns {#declaring-columns}

A table's columns are described by `<sparql-column>` elements, nested in a
`<sparql-columns for="<queryId>">` container that names the base query once:

```html
<sparql-async id="taxa">
  SELECT ?taxon ?name ?rank WHERE { ?taxon a ?? .
    OPTIONAL { ?taxon schema:name ?name } OPTIONAL { ?taxon dwc:taxonRank ?rank } }
</sparql-async>
<sparql-columns for="taxa">
  <sparql-column var="taxon" label="Taxon" icon></sparql-column>
  <sparql-column var="rank" label="Rank" tip="Rank in the taxonomic hierarchy" filter></sparql-column>
</sparql-columns>
```

| Attribute | Description |
|---|---|
| `var` | **Required.** The SELECTed variable this column shows. |
| `label` | Header title. Without it the header is the raw variable name. |
| `tip` | Hover explanation on the header. |
| `filter` | Give the column a control. Bare = infer the kind; or force `select` / `text` / `range`. |
| `type` | `iri` / `string` / `number` / `date`. Inferred from the data when omitted. |
| `path` | Property path that produces (and filters) the value. |
| `root` | Anchor variable for `path`, when it is not the class-membership key. |
| `icon` / `badge` / `group` | Resource icon / Tabler badge / initial grouping. |
| `hidden` | Keep the variable, drop the column from view. |
| `width` | Fixed width: `180`, `180px`, `20%`. |
| `minimum` | Another SELECTed boolean variable; where a row binds it true the cell reads `≥ value` (a lower bound). Sort, filter and exports keep the plain value. Declare the flag `hidden`. |

`order` goes on the **container**, not a column: `<sparql-columns for="x" order>` makes
declaration order the column order, with any undeclared columns following in query
order. It is opt-in because most tables declare only the few columns they have
something to say about, and reordering by that partial list would silently promote them
over the ones the query author put first.

`hidden` keeps the variable in the data, so it still drives grouping, the row icon and
the CSV/XLSX exports — it only takes the column off screen. It cannot be combined with
`filter` (the control hangs off a header the column no longer has); startup rejects it.

A column built by `GROUP_CONCAT(…; separator="; ") AS ?x` is **grouped per value**: the
user groups by it and each row is shown once under every value it joins ("A; B" lands
in group A and in group B), while the cell keeps the joined text and the exports keep
one line per row. It is detected from the query — nothing to declare — and only an
explicit, non-empty `separator` qualifies; omit it (the default joins with a space) to
group on the joined string instead. Choose a separator the values cannot contain.

**A table is faceted exactly when one of its columns declares a filter** — there is
nothing else to switch on. Every `var` must be SELECTed in the base query: a
declaration hangs off that column's header, and one with no matching column is skipped
with a console warning. These are non-void custom elements, so `<sparql-column>` always
needs an explicit closing tag.

**A bare `filter` picks its control from the data**: few distinct IRIs (up to the
200-value enumeration cap) or a small repeating vocabulary become a checkbox list,
numbers and dates a range, everything else a text search. Declare
`filter="select|text|range"` only where you disagree.

**Text search on an IRI column matches the label**, never the IRI string — locally
against the displayed text, on the backend through
`rdfs:label|skos:prefLabel|schema:name` (`facet.LabelPath`). Declaring `path=` pins one
property instead, which is also the faster shape on a large class: it anchors the
filter on the membership triple, before the `OPTIONAL`s run.

Column declarations carry configuration, never content, and are hidden by a rule in
`static/css/tabler_overrides.css` — they need no `class="d-none"`.

#### When is a declaration actually required? {#filter-declaration-rule}

Filtering works without any declaration far more often than the attribute table
suggests. One question decides it: **can local filtering answer authoritatively?**

Whenever the loaded rows *are* the whole answer, **every column gets a funnel
automatically** — its control inferred from the data (a select for a small controlled
vocabulary, a range for numbers and dates, a text box otherwise) — and it filters those
rows locally. Columns also feed the global search box, and Tabulator's own per-column
input row is still there behind the card menu's *Show column filters*. So no declaration
is needed to filter at all: a `<sparql-column>` there only adds a `label`, a `tip`, a
`type` override, or a pinned control. That covers `sparqlTable` always (it is entirely
local), and `sparqlAsyncTable` whenever its working set holds the whole class.

The automatic funnel is deliberately withheld on an **incomplete** working set. An
undeclared column has no `path=`, so its funnel could only ever filter the loaded
sample while appearing to filter the whole class — so instead of offering one, the
console names the column and asks for a declaration. Declared columns are unaffected:
they keep their funnel and their backend tier everywhere.

A declaration starts to matter only for an **incomplete** working set, where the rows
on screen are a sample and the backend has to be reached for the truth:

| Column shape | Needed |
|---|---|
| Plainly projected variable (including `OPTIONAL`, and a plain `BIND`) | Nothing. Column mode filters `?var` directly. |
| The same, on a large class | `path=` — for cost, not correctness. |
| `BIND` inside a `UNION` branch | Nothing, and `path=` is impossible — no property path reaches the value. |
| Aggregate alias (`(GROUP_CONCAT(…) AS ?x)`, `SAMPLE`, `MIN`/`MAX`) | `root=` **and** `path=`. |
| `COUNT` alias | Cannot be filtered at all — leave it unfiltered, sorting covers the need. |
| Anchor is not the class-membership key | `root=` (with `path=` alone the key var is sniffed). |
| Rows hanging off the page resource | `root="??"` (instance mode). |

Two of those rows are worth spelling out.

`path=` **on a large class is a performance declaration.** Without it the column-mode
enumeration wraps and re-runs the entire base query to collect the dropdown's values;
with it, values enumerate off the membership triple and the constraint injects as a
`FILTER EXISTS` right after it, before the `OPTIONAL`s run. Both are correct; only one
is fast.

**An aggregate alias fails silently without `root=`+`path=`.** The alias exists only in
the projection, so a `FILTER` naming it raises a per-row evaluation error, every row is
dropped, and the store answers `200` with an empty result — indistinguishable from *no
matches*. `internal/column` rejects this combination at startup for exactly that
reason. Filter the underlying property instead, which is also better semantics on a
multi-valued path.

Finally, two things stay declaration-only whatever the query shape, because they are
author intent rather than anything derivable from the data: `label` / `tip`, and a
`type` override where `type` inference — which reads a single sample binding — would
guess wrong and offer a range control that silently matches nothing.

### `sparqlGraph`

Embeds an interactive RDF graph (Graph Explorer, an Ontodia fork) that draws and lays
out a set of IRIs at initialization.

| Parameter | Type | Default | Description |
|---|---|---|---|
| `id` | `string` | `"sparql-graph"` | DOM id suffix; allows multiple graphs on one page. |
| `iris` | `[]string` | — | IRIs to draw at initialization. |
| `iri` | `string` | — | Convenience alias for a single starting IRI, appended to `iris`. |
| `endpointUrl` | `string` | fallback | URL the browser posts SPARQL to — pass `.GraphQueryURL`, the same-origin `/api/sparql` proxy. Never an endpoint URL: the upstream host and its credentials stay server-side (`internal/sparqlproxy`). |
| `height` | `string` | `"calc(100vh - 200px)"` | CSS height of the container. |
| `lazy` | `bool` | `false` | Defer initialization until a `graph:init` event fires on the `-root` element. |
| `construct` | `string` or `(list …)` | — | A SPARQL CONSTRUCT whose result *is* the diagram, or several, posted in parallel and combined (see below). `iris` is then ignored. |
| `projection` | `string` | — | With `construct`: a named JS projection that turns the CONSTRUCT results into the diagram's triples first. `"ontology"` = `static/js/ontology-projection.js`. |
| `omitPageIri` | `bool` | `false` | Do not add the page's `?iri=` as a starting IRI, so the graph shows exactly `iris` (used by the `dcmitype:Collection` page to draw members without the collection). |
| `layout` | `string` | `"network"` / `"tree-right"` | First layout: `network`, `tree-down`, `tree-right` or `radial`. The default is `tree-right` with `construct`, else `network`. |
| `hideTypeEdges` | `bool` | `false` | Start with `rdf:type` / `rdfs:subClassOf` edges hidden (the user can show them again). |
| `title` / `icon` | `string` | `"Graph"` / `"share-2"` | Card header title and Lucide icon. |

The partial self-loads the Graph Explorer CDN bundle (with SRI), once per page. The
`?iri=` URL parameter is honored as an additional starting IRI unless `omitPageIri` is set.

**What every graph gets** (both partials, no parameters needed): Visoto's own floating
toolbar instead of GE's — Add resource, Find on canvas, Layout ▾ (Network, Tree ↓,
Tree →, Radial, Layout options), Pan / Select, Undo / Redo, zoom and Fit, Details,
List view, Classes and namespaces, label language, Save / Export ▾, help — plus a
selection bar, pinning, autosave per page and graph `id`, and inline error messages
with Retry. The first layout is Network for a browse graph and Tree → for a `construct`
or schema diagram. Give each graph on a page its own `id`: the id keys its autosave.
User guide: `/graph-help.html`. Code: `static/js/graph-kit.js` and the `graph-*.js`
files it installs; `static/js/ge-adapter.js` is the only file that talks to GE.

**Construct mode.** With `construct`, the graph does not browse the endpoint: the
browser posts the query once (through the `/api/sparql` proxy) and draws exactly the
returned triples from an in-memory provider (`static/js/graph-memory-store.js`). Use it
when the edges you want do not exist verbatim in the data. Mapping:

- an IRI with an `rdf:type`, or at either end of an IRI-valued triple, is a node;
- `<node> <p> "literal"` is an attribute row in the node's box;
- `<a> <p> <b>` is an edge of type `<p>`;
- `rdfs:label` labels nodes, and — for IRIs that are not nodes — the edges and
  attribute rows whose predicate they are. Labels in every language may be returned;
  the page language is shown.
- `<node> a <urn:visoto:Name>` is a presentation marker, not data: the node gets a
  CSS hook (`#vs-Name` on its thumbnail URL, selected in `ontodia_overrides.css`),
  and the marker's `rdfs:label` becomes the box's type line. Defined today:
  `ExternalClass` (shaded darker) and `AnyResource` (dashed border).

The left panel's class tree lists the diagram's nodes typed `owl:Class` / `rdfs:Class`,
nested by the `rdfs:subClassOf` edges between them; picking one lists that class and its
subclasses under Instances, ready to drag onto the canvas.

`??` is replaced by `<iri>` in the browser, so pass `iri`. The proxy does no prefix
expansion and no `visoto:` magic properties: declare every `PREFIX`. The query is a Go
raw string, since it is a parameter rather than a `<sparql-query>` tag:

```html
{{ $q := `PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#>
CONSTRUCT { ?d ?p ?r . ?p rdfs:label ?l } WHERE { ?p rdfs:isDefinedBy ?? ; rdfs:domain ?d ; rdfs:range ?r ; rdfs:label ?l }` }}
{{ template "sparqlGraph" (dict "id" "model" "iri" .ResourceIRI "construct" $q "endpointUrl" .GraphQueryURL) }}
```

**Several queries, and projections.** `construct` also takes a list —
`"construct" (list $q1 $q2)` — posted in parallel; any one failing fails the diagram
(with Retry). Their triples are concatenated, blank nodes scoped per response (QLever
names them per response, so `_:u0_u` would otherwise merge across queries). Blank
nodes never reach the diagram: a query that returns them needs a `projection`, a JS
module that turns the combined facts into the triples above before they are drawn.

`templates/instances/owl%3AOntology.html` is the reference use: an ontology as a UML
class diagram. Its three queries (`$core`, `$owl`, `$shacl`) only extract facts —
members, generalizations, one record per way a property is described — and the
`ontology` projection makes every drawing decision. Requirements and the reasons behind
each rule: `.project/intent/ontology/ontology-construct.md`.

### `schemaGraph`

Reconstructs an informal schema from the data actually present around a resource and
renders it as a UML-style class diagram — class boxes with datatype-attribute rows,
object properties as labeled edges.

Takes the same `id` / `iri` / `endpointUrl` / `height` / `lazy` / `title` / `icon`
parameters as `sparqlGraph`. The mode is auto-detected client-side: for a class it
derives the schema from a sample of up to 50 instances; for an instance it derives it
from that one resource, anchored on a detected class.

```html
{{ template "schemaGraph" (dict "iri" .ResourceIRI "endpointUrl" .GraphQueryURL "lazy" true) }}
```

### `sparqlMap`

A Leaflet map of the resource's geometry. It uses swisstopo base maps (map and aerial), and OpenStreetMap when the geometry lies outside Switzerland. There is no query to write: after paint, `static/js/sparql-map.js` probes for the geometry through the `/api/sparql` proxy in this order:
- `?? geo:hasGeometry/geo:asWKT`
- `?? geo:asWKT`
- `schema:latitude`/`schema:longitude`
- WGS84 `geo:lat`/`geo:long`

The WKT is parsed by `static/js/wkt.js`, which accepts CRS84 or EPSG:4326 only; any other CRS shows a message instead of drawing. When a geometry address is on `geo.ld.admin.ch` but has no WKT on the current endpoint (as for LINDAS municipalities and cantons), a second query fetches it with a federated `SERVICE <https://geo.ld.admin.ch/query>`. The card renders hidden and stays hidden when the resource has no geometry.

| Parameter | Description |
|---|---|
| `id` | DOM id suffix, default `sparql-map`. |
| `iri` | The resource to map. |
| `endpointUrl` | Pass `.GraphQueryURL`. |
| `height` | CSS height, default `calc(100vh - 200px)`. |
| `lazy` | Draw only on a `map:init` event (for a map in a hidden container). |
| `tab` | This map backs the header's **Map** view button (base layout only). |
| `via` | A property (CURIE) to follow first, for a resource without geometry of its own: `"via" "schema:hasPart"` draws a district as its municipalities. |
| `title` / `icon` | Card title and Lucide icon, default "Map" / `map`. |

Every resource page already has a **Map** view: its button appears only when the probe finds geometry. Embed the partial in a template only to show the map inline, as `instances/geo%3AFeature.html` does:

```html
{{ template "sparqlMap" (dict "id" "feature-map" "iri" .ResourceIRI "endpointUrl" .GraphQueryURL "height" "400px") }}
```

### `sparqlMetric`

Async metric card, loaded via HTMX after the page renders. Pairs with `<sparql-async>`.

| Parameter | Description |
|---|---|
| `queryId` | Must match the `id` of a `<sparql-async>` element. |
| `title` | Card label. |
| `href` | Optional link URL for the metric. |
| `icon` | Path to an SVG icon. |
| `iri` | Optional resource IRI, substituted for `??` in the query. |
| `class` | Optional CURIE/IRI of the class the query counts. Set it only when the query is exactly `COUNT(DISTINCT ?x) WHERE { ?x a <class> }`: on an endpoint with daily class statistics the number then comes from the latest snapshot (if no older than two days) and the card gains a 30-day sparkline. Other endpoints run the query. |

| `caption` | Optional plain-language line under the count, built with `tHTML`. A second live count goes inside it with `inlineMetric "<sparql-async id>"`, passed as data so each translation places it: `"caption" (tHTML "page.home.conceptsCaption" "codes and terms in {{.N}} code lists" (dict "N" (inlineMetric "conceptSchemeCount")))`. |

A count the endpoint cannot answer within the configured timeout shows "Count
timed out" / "Count unavailable" with an "Open query" link, never `0`.

### `bnodeTree` {#bnodetree}

The outgoing blank nodes of a resource as a tree ("Nested structure"): nested
key/value blocks, RDF lists as numbered lists, `sh:in` / `owl:oneOf` as chips,
`sh:or` / `sh:and` / `sh:xone` with a caption, a blank node reached twice shown
once with a numbered marker, and a dashed line where the depth limit (5 levels)
cuts the tree off. The card header has the usual ⋮ menu: download as Turtle,
JSON-LD or N-Triples, copy as Turtle, execute the query on the endpoint.

The Data view of every resource appends one automatically, below "All Triples".
Add one to a page template where the structure belongs in the page itself:

```html
{{ template "bnodeTree" (dict "iri" .ResourceIRI) }}

<!-- On a cube page: the dimensions of its observation constraint, which is an
     IRI resource whose property shapes are blank nodes. -->
{{ template "bnodeTree" (dict "iri" .ResourceIRI "via" "cube:observationConstraint") }}
```

| Parameter | Description |
|---|---|
| `iri` | Required. The root resource. |
| `property` | Only expand blank nodes under this predicate (CURIE or full IRI). |
| `via` | One predicate (CURIE or full IRI, no property paths) followed to IRI roots first. |
| `collapsed` | Start with every node closed; each header then shows a one-line summary. |
| `trigger` | HTMX trigger, default `load`. The Data view passes `showData`. |
| `title` / `icon` | Card header, default "Nested structure" / `brackets`. |
| `anchor` | Id for the card. Avoid ids ending in `-tree`: `wunderbaum_overrides.css` caps those at 600px. |

The whole structure comes from **one** result set (`internal/bnodetree`),
because blank-node labels are only stable within it. A cheap query down to
level 2 runs first; only when the structure goes deeper is the full-depth query
sent, whose result replaces it. The full query is expensive on QLever (it
evaluates every level bottom-up), so if it fails the level-2 result is shown
with a "could not be loaded" marker instead of an error, and is not cached. When the
resource has no outgoing blank nodes the placeholder removes itself and
nothing is rendered. The query is capped at 5,000 rows; a larger structure is
shown with a "shown incomplete" note.

Skolem IRIs (`…/.well-known/genid/…`, which i14y uses for its `sh:in` lists)
are walked like blank nodes, so their lists show as chips too. Downloads keep
them as IRIs.

### `shapeSummary` {#shapesummary}

A SHACL shape in plain language, one short line per property. First whom the
shape applies to, then per property path its cardinality, value type and further
conditions, e.g. **Publisher** `dct:publisher` — required, exactly one · of type
Agent. Lines are built from fixed, translated phrases (keys `shape.*`), so the
same summary reads correctly in every UI language.

```html
{{ template "shapeSummary" (dict "iri" .ResourceIRI) }}
```

| Parameter | Description |
|---|---|
| `iri` | Required. The shape (a node shape, or a single property shape). |
| `collapsed` | Start with the card body closed. |
| `trigger` | HTMX trigger, default `load`. |
| `title` / `icon` | Card header, default "Summary" / `book-open-text`. |

What it explains:
- all of SHACL Core
- the cube.link terms of cube constraints: dimension type, `qudt:scaleType` /
  `qudt:unit`, `meta:dataKind`, `meta:dimensionRelation`, `meta:inHierarchy`

Anything else appears as an "Also:" line, so nothing is dropped silently.
Property shapes with the same path are merged into one line. DCAT-AP splits a
shape across a range file and a cardinality file that share shape IRIs.

The rules are in `internal/shapeprose`. `GET /api/shape-summary` runs one query
(`bnodetree` with `RootTriples` and `WithProperties`, down to level 3) and
renders the card. When the resource is no shape, the placeholder removes itself.
It is used on the `sh:NodeShape`, `sh:PropertyShape` and `cube:Constraint`
instance templates.

---

## Available Component Templates

Components are called with `{{ template "<name>" . }}` — pass the full `.` context. They contain their own `<sparql-query>` blocks which are auto-discovered and executed alongside the page's queries.

| Component | Description |
|---|---|
| `pageHeader` | Standard page header: title and subtitle from `.Title` / `.Subtitle`, and a query for the `rdf:type` list. Defines the `pageTitle`, `metaTitle`, `metaIcon`, `pageSubtitle`, and `pageClasses` blocks. **Include this in almost every template.** |
| `literals` | Renders all literal (non-IRI) properties of the resource in a `sparqlGrid`. |
| `relationships` | Renders outgoing and incoming IRI-valued relationship tables (expanded by default). Call as `(dict "page" .)`; add `"collapsed" true` to start collapsed. |

> Subclass/superclass, ontology and SHACL tables are **not** components any more.
> They are part of the resource page's **Schema** view, declared as `<sparql-async>`
> queries in `layout/base.html`, so every resource page has them without asking and
> they only run when that tab is first opened. Do not add them to a page template.

---

## Layout Blocks

The base layout (`templates/layout/base.html`) provides named blocks that page templates can override with `{{ define "blockName" }}...{{ end }}`:

| Block | Description |
|---|---|
| `pageTitle` | Page heading (rendered as H1). |
| `metaTitle` | Browser tab title. |
| `metaIcon` | Browser tab icon (favicon) URL, e.g. `/static/img/search.svg`. Defaults to `resourceIcon`. |
| `pageSubtitle` | Subtitle displayed below the heading. |
| `pageClasses` | `rdf:type` list shown below the title. |
| `breadcrumb` | Breadcrumb trail (`<li>` elements). |
| `pageContent` | Main content area. **Required — every template must define this.** |

The `pageHeader` component defines `pageTitle`, `metaTitle`, `metaIcon`, `pageSubtitle`, and `pageClasses` automatically — include it and you only need to define `breadcrumb` and `pageContent`.

### Page title and subtitle {#page-title-and-subtitle}

`.Title` and `.Subtitle` are resolved once per page by the server
(`internal/sparql/labels.go`), the same way every IRI in a table gets its label:

- **Candidates:** the alternatives of the `label` (title) and `description`
  (subtitle) magic properties in `visoto.config`, in written order.
- **Ranking:** language first — the page language, then the site languages in
  their configured order (`""` = untagged), then any other language — and within
  one language, the earlier property.
- **Result:** always exactly one value. A title falls back to the IRI's last
  segment; a resource without a description has an empty subtitle.

A template that defines its own `pageTitle` writes `{{ .Title }}`; there is no
language FILTER to repeat.

---

## Step-by-Step: Creating a Template for `schema:Person`

This walks through creating `templates/instances/schema%3APerson.html`.

### Step 1: Compute the filename

The RDF type is `schema:Person`. Assuming `schema:` is in `rdf.prefixes`:

```sh
python3 -c "import urllib.parse; print(urllib.parse.quote('schema:Person', safe=''))"
# → schema%3APerson
```

Filename: `schema%3APerson.html`. This is an instance template (for resources that *are* a `schema:Person`), so place it in `templates/instances/`.

### Step 2: Write the template file

```html
{{ template "pageHeader" . }}

{{ define "breadcrumb" }}
  <li class="breadcrumb-item">
    <a href="/resource?iri=schema%3APerson">Person</a>
  </li>
{{ end }}

<sparql-query id="colleagues" class="d-none">
  SELECT ?colleague ?name WHERE {
    ?? schema:colleague ?colleague .
    OPTIONAL { ?colleague schema:name ?name . }
  }
</sparql-query>

{{ define "pageContent" }}
  {{ template "literals" . }}

  <div class="row row-deck row-cards">
    <div class="col-12">
      {{ template "sparqlTable" (dict
        "result" .QueryResults.colleagues
        "id" "colleagues"
        "title" "Colleagues"
        "icon" "users")
      }}
    </div>
  </div>

  {{ template "relationships" (dict "page" .) }}
{{ end }}
```

### Step 3: Run the server

```sh
go run ./cmd/visoto/
```

If it is already running in debug mode, it picks up the new file by itself.

Visit `/resource?iri=<IRI-of-a-person>` — the new template renders automatically.

### Step 4: Conditionally show endpoint-specific content

```html
{{ if eq .EndpointTag "lindas" }}
  <a href="https://ld.admin.ch/...">Open in LINDAS</a>
{{ end }}
```

See [configuration.md#named-endpoints](configuration.md#named-endpoints) for how `tag` is configured on endpoints.

---

## Tips

- Check `.QueryResults.<id>.Error` in your template to show a friendly message when a query fails.
- Use `{{ .TemplateName }}` in a comment or debug block to confirm which template is being rendered.
- Use `logging.level = "DEBUG"` in your config to see which template Visoto selected and why.
- The `default.html` templates in `classes/` and `instances/` are good starting points — copy and customize one.
