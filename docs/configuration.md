# Configuration Reference

Visoto is configured via a `visoto.config` file in TOML format. The file must be in the working directory where the server is started. Configuration is loaded once at startup — restart the server to apply changes.

To create your config file:
```sh
cp visoto.config.example visoto.config
```

## File Structure

```toml
[application]
# ... application settings

[[application.sparqlEndpoints]]
# ... one block per named endpoint (repeatable)

[rdf]
# ... RDF prefix declarations, type priority, magic properties

[[ontologies]]
# ... one block per importable ontology (repeatable)

[mcp]
# ... MCP server settings (currently unused)

[logging]
# ... log level, format, output
```

---

## `[application]`

| Field | Type | Default | Description |
|---|---|---|---|
| `port` | integer | `8080` | HTTP port to listen on. The example config uses `8060` — set this explicitly, as the code default differs. |
| `sparqlEndpoint` | string | — | Fallback SPARQL endpoint URL. Used when no named endpoints are configured or when the selected named endpoint cannot be resolved. |
| `timeout` | integer | `30` | Per-query timeout in seconds for all SPARQL requests. |
| `gemini_api_key` | string | — | Google Gemini API key for the AI chat at `/api/chat`, used **only when there is no [`[ai]`](#ai) section**: it then becomes one Gemini provider and one default model. The rest of the app works without it. Get a key at [aistudio.google.com](https://aistudio.google.com/app/apikey). |
| `allow_private_upload_urls` | boolean | `false` | Allows the URL mode of `/api/upload` to fetch from loopback, private and link-local hosts. Off by default as an SSRF guard — enable only in a local test environment where you need to upload from e.g. `http://localhost`. |
| `max_upload_mb` | integer | `200` | Largest body `/api/upload` accepts, in MiB — the uploaded file or the fetched URL. Larger uploads are rejected with 413, never stored truncated. |
| `metrics_token` | string | — | Bearer token that guards `GET /metrics` (Prometheus text format, e.g. for a Grafana Cloud scrape job — see `docs/deployment.md`). Without it `/metrics` answers 404. Keep the value in `.env` and reference it as `"${VISOTO_METRICS_TOKEN}"`. |
| `feedback_url` | string | — | GitHub "new issue" URL behind the topbar feedback button, e.g. `https://github.com/pdacton/visoto/issues/new?template=feedback.yml`. The browser appends the visitor's title and text plus the page context (URL, endpoint, language, browser) as query parameters: with `template=` in the URL they fill that issue form's `description` and `context` fields (see `.github/ISSUE_TEMPLATE/feedback.yml`). They are always sent as `body` too, which GitHub uses when that form is not (yet) on the default branch. Must be `https://`; unset hides the button. |
| `default_language` | string | `"en"` | Language used when a request expresses no usable preference. Must be one of the codes in `[[application.languages]]`. See [UI languages](#ui-languages). |

---

## Shared graph layouts {#graph-layouts}

Graph Explorer canvases can be shared with every visitor (toolbar → Save →
*Share layout*). They live in `data/graph_layouts.db`, keyed by endpoint, page
(path plus its `iri` parameter) and graph id; see `/api/graph-layouts` in the
API docs.

```toml
[application.graph_layouts]
mode = "open"          # "off" (default) serves stored layouts but refuses new ones
keep_per_page = 20     # snapshots kept per page and graph (the default is never pruned)
max_bytes = 524288     # largest accepted layout, in bytes
max_rows = 50000       # total snapshots before sharing is refused
```

With `mode = "open"` anyone can share a layout, which becomes that page's
default, and anyone can make an older kept snapshot the default again (a
revert). A visitor's own autosave still wins over the shared default.

---

## UI languages {#ui-languages}

The interface is translated per request. `[[application.languages]]` is the
closed set the site offers, in the order the topbar picker lists them:

```toml
[application]
default_language = "en"

[[application.languages]]
code  = "de"
label = "Deutsch"

[[application.languages]]
code  = ""
label = "No language"
```

| Field | Description |
|---|---|
| `code` | The value carried by the `site-lang` cookie and the `X-Site-Lang` header, and the name of the `locales/<code>.toml` catalog. Each non-empty code needs that catalog, or startup fails. |
| `label` | The text the picker displays. A literal, not a message key — one label per code, the same in every locale. Conventionally the language's own endonym ("Deutsch", not "German"), so the list reads identically whichever language the page is rendered in. That is what a reader scanning for their own language needs. |

The empty `code` is a legal, deliberate member: it is the **"no language"**
choice in the picker. For UI strings it renders the base (English) catalog; the
semantics reserved for it in RDF literal filtering are "untagged literals only".

> **TOML ordering.** `[[application.languages]]` is an array of tables, so every
> bare key written after it belongs to that table rather than to `[application]`.
> Keep `port`, `timeout`, `gemini_api_key`, `default_language` and friends
> *above* the language blocks — otherwise they silently move, with no parse
> error. `TestExampleConfigParses` guards the shipped example against exactly
> this.

### How a request's language is resolved

In order, first usable wins:

1. the `X-Site-Lang` request header,
2. the `site-lang` cookie,
3. `Accept-Language`, matched against `languages` with CLDR-aware matching,
4. `default_language`.

Every branch is validated against `languages`, so an unconfigured code can never
reach the renderer — it falls back to `default_language` instead.

In production Caddy collapses the cookie and `Accept-Language` into a single
normalized `X-Site-Lang` before the shared cache and folds that header into the
cache key, so only step 1 runs. Steps 2 and 3 are what make the same code behave
correctly in development, where there is no cache in front.

### Caddy language maps {#caddy-language-maps}

Caddy turns the `site-lang` cookie (or, without one, `Accept-Language`) into the
`X-Site-Lang` header that its cache is keyed on, and it cannot read this file. Its
two language maps are therefore **generated** from `languages` and
`default_language`: `deploy.sh` runs

```bash
go run ./cmd/caddylang visoto.config > site-lang.caddy
```

and the `Caddyfile` imports `site-lang.caddy` (gitignored; mounted into the Caddy
container by `docker-compose.yml`). Adding or removing a language is a change to
this file plus its `locales/<code>.toml` catalog — nothing in the `Caddyfile`.
For a local `docker compose up`, run the command above once first.

The maps list each configured code explicitly instead of capturing any code: the
map output is part of the cache key, so a capture would let any client create new
cache variants. An unknown code falls back to `default_language`.

Changing the list changes the shared-cache keys; `deploy.sh` recreates Caddy,
which also empties its cache.

### Response caching

Because the language now comes from a cookie rather than the URL, every response
carries `Cache-Control: public, max-age=0, must-revalidate` and an
`ETag: "<lang>-v<hash>"`, and `Vary` names `X-Site-Lang` when that header was
present and `Accept-Language` otherwise. Browsers therefore revalidate on every
navigation — which is what stops a language switch from re-serving the previous
language out of the private cache — and get a cheap `304`. Responses a handler
marks cacheable additionally carry `s-maxage=21600`, so Souin still serves them
for six hours and answers those revalidations itself.

---

## `[[application.sparqlEndpoints]]` — Named Endpoints {#named-endpoints}

Each `[[application.sparqlEndpoints]]` block defines one entry in the endpoint-switcher sidebar menu. You can define as many as you need.

| Field | Type | Default | Description |
|---|---|---|---|
| `name` | string | required | Display name shown in the sidebar menu (e.g., `"LINDAS prod"`). |
| `url` | string | required | Full SPARQL endpoint URL. |
| `slug` | string | required | Unique, URL-safe identifier for this endpoint. See [Slugs](#slugs) below — startup fails if slugs are missing or duplicated. |
| `default` | boolean | `false` | Marks this endpoint as pre-selected when the app starts. At most one endpoint should have `default = true`. Also used as the fallback when resolving `.EndpointTag` in templates. |
| `monitor` | boolean | `false` | Enables health monitoring for this endpoint. Monitored endpoints appear on the `/monitoring` dashboard with response-time history stored in `./data/`. |
| `tag` | string | `""` | A logical group label (e.g., `"lindas"`, `"stadtzuerich"`). The tag of the currently selected endpoint is exposed to templates as `.EndpointTag`, allowing templates to conditionally show endpoint-specific content. |
| `search_provider` | string | `"stardog"` | Full-text search backend for this endpoint: `"stardog"`, `"graphdb"` (Simple FTS), `"graphdb-lucene"` (auto-discovered Lucene connectors), `"fuseki"`, `"qlever"` or `"sparql-query"`. Different triple stores expose FTS through different vendor predicates; `"sparql-query"` is the portable `CONTAINS` fallback that needs no index. Also exposed to templates as `.SearchProvider`, the hint pages use to pick an engine-specific query. |
| `class_stats` | boolean | `false` | Counts the instances of every used class once a day (07:00 Swiss time — after LINDAS's nightly reloads — plus a catch-up at startup when the last run is over a day old) and keeps the history in `./data/classstats.db`. On GraphDB the counts come from the index statistics, one query per class (≈35 s for all of LINDAS); other stores get a live `COUNT` per class with a 60 s timeout and a 30-minute run budget. Feeds the Graph Explorer class tree, the "Class instances" card on `/monitoring`, the MCP tools `count_instances` / `class_trends`, and `/metrics`. See [Class statistics](#class-statistics). |
| `class_stats_from` | string | — | Slug of an endpoint with `class_stats = true` whose counts this endpoint serves — for a cached twin of the same store (`lindas-cached` → `lindas-prod`), so it is not counted twice. Startup fails if the slug does not name a collecting endpoint. |
| `prefixes` | list of strings | — | Redeclares [`[rdf] prefixes`](#rdf) for this endpoint only, in the same formats. See [Per-endpoint prefixes](#endpoint-prefixes). |
| `magic_properties` | table | — | Replaces [`[rdf.magic_properties]`](#magic-properties) entries for this endpoint only. |
| `property_table_rows` | int | — | Entities a [`propertyTable`](templating.md) loads at most from this endpoint, for a store that delivers large results slowly. Filters and search still cover the whole class. |
| `export_provider` | string | auto | Overrides how named-graph export is performed: `"graphdb"`, `"gsp"` (Graph Store Protocol) or `"construct"`. Autodetected when omitted. |
| `access_token` | string | — | Bearer token for write operations (upload, graph deletion). Takes precedence over `username`/`password`. |
| `username` / `password` | string | — | Basic-auth credentials for write operations, used only when `access_token` is absent. |

### Class statistics {#class-statistics}

A daily run per `class_stats` endpoint:

1. **Store size and engine.** `COUNT(*)` over GraphDB's statistics pseudo-graph
   (`<http://www.ontotext.com/owlim/system#statistics>`); a result above 0 means
   GraphDB. Elsewhere a plain `COUNT(*)` with a 10 s timeout.
2. **Classes.** The declared classes (`rdfs:Class` / `owl:Class`) that have
   instances, directly or through a subclass (`classstats.ClassTreeQuery`),
   plus every type used without being declared (`SELECT DISTINCT ?t { ?s a ?t }`,
   ≈60 s on LINDAS prod — 142 such types, `dwcFP:TaxonName` among them — so it
   runs here once a day with a 3-minute timeout, never per request). If that
   query fails, the run counts the declared classes only.
3. **One count per class**, one after the other. On GraphDB the statistics
   answer a single bound pattern `?s a <C>` from the index (0.2 s even for 14 M
   instances, approximate); batching classes with `VALUES` defeats that and
   falls back to a live count, so the collector never batches.

The Graph Explorer Classes panel reads the tree from `/api/class-tree` on these
endpoints (with count badges) instead of running GE's own query, which counts
over the whole store and times out on LINDAS. Other endpoints keep GE's query.
The undeclared types the last run counted are appended to the tree as
top-level classes, labelled where they have an `rdfs:label`. The topbar search
suggests classes for a typed CURIE (`dcat:`) from the same tree.

### Per-endpoint prefixes {#endpoint-prefixes}

Some vocabularies have two namespaces in the wild; schema.org exists as both
`http://schema.org/` (LINDAS) and `https://schema.org/` (Stadt Zürich). An
endpoint can redeclare a global prefix so that the same template works on both:

```toml
[[application.sparqlEndpoints]]
name = "Stadt Zürich"
slug = "stadt-zuerich"
prefixes = ["schema: https://schema.org/"]
```

An entry replaces the global prefix of the same name (new names are appended).
The merged list is used for everything sent to or derived from that endpoint:

- the PREFIX block of every template query, including prefixes used by
  [magic properties](#magic-properties);
- IRI shortening and therefore template resolution. `https://schema.org/DefinedTerm`
  shortens to `schema:DefinedTerm` and finds `schema%3ADefinedTerm.html`;
- `type_priority`, whose entries are moved into the endpoint's namespace.

- the graph views in the browser. Every page carries the merged list in a
  `#vs-prefixes` island (`static/js/prefixes.js`). Graph Explorer's label
  query, link styling, the default tree reversal, the filter panel's namespace
  names and the Turtle export all take their namespaces from it.

The mechanism has no built-in direction. The global list can just as well
declare `schema:` as `https://schema.org/`, with an endpoint overriding it back
to `http://schema.org/`.

Don't query both spellings at once (`(schema:name|schema2:name)`). That doubles
the cost, and on Stadt Zürich it turns a 46 s query into a timeout.

### Slugs {#slugs}

The `slug` is the **only** endpoint identifier that travels over the wire. It appears
in shareable links as `?endpoint=<slug>`, in the `selectedEndpoint` cookie, and in
`/api/*` request parameters. Endpoint URLs and display names are never exposed as
identifiers.

Slugs must be unique (compared case-insensitively); `config.Load()` returns an error at startup
if any endpoint is missing a slug or two endpoints share one. A config parse error
also skips the `PORT` override (see [Environment Variables](#environment-variables)),
so check for `config loaded successfully` in the startup log if the server binds an
unexpected port.

### Example: minimal endpoint

```toml
[[application.sparqlEndpoints]]
name = "My endpoint"
url = "https://example.org/sparql"
slug = "my-endpoint"
default = true
monitor = false
tag = "myendpoint"
```

### Example: multiple endpoints with monitoring

```toml
[[application.sparqlEndpoints]]
name = "Prod"
url = "https://example.org/sparql"
slug = "prod"
default = true
monitor = true
tag = "myendpoint"

[[application.sparqlEndpoints]]
name = "Staging"
url = "https://staging.example.org/sparql"
slug = "staging"
monitor = true
tag = "myendpoint"
```

### Using `tag` in templates

The `.EndpointTag` value is available in every template. Use it to show endpoint-specific links or content:

```html
{{ if eq .EndpointTag "lindas" }}
  <a href="https://ld.admin.ch/...">Open in LINDAS</a>
{{ end }}
```

See [docs/templating.md](templating.md) for the full template data model.

---

## `[rdf]`

| Field | Type | Default | Description |
|---|---|---|---|
| `prefixes` | list of strings | — | RDF prefix declarations. Prepended to every SPARQL query and used to compute shortened IRIs in the UI. |
| `type_priority` | list of strings | — | Full IRIs of RDF types. When a resource has multiple `rdf:type` values, template resolution tries types in this order. |
| `magic_properties` | table of strings | — | Maps a `visoto:<key>` token to a property path, expanded in template queries. See [Magic properties](#magic-properties) below. |

### Prefix format

Three notations are accepted (all equivalent):

```toml
prefixes = [
  # SPARQL notation
  "PREFIX skos: <http://www.w3.org/2004/02/skos/core#>",
  # Turtle notation
  "@prefix dct: <http://purl.org/dc/terms/> .",
  # Short notation
  "schema: http://schema.org/",
]
```

### `type_priority`

When a resource has multiple `rdf:type` values, Visoto tries to find a template for each type in the order listed here. Types not in the list are tried after the prioritized ones, in their original order.

```toml
[rdf]
type_priority = [
  "https://schema.ld.admin.ch/ZefixOrganisation",
  "http://schema.org/Organization",
]
```

In this example, if a resource is both a `ZefixOrganisation` and an `Organization`, the `ZefixOrganisation` template wins (if it exists).

See [Template Resolution](templating.md#template-resolution) for the full lookup algorithm.

### Magic properties {#magic-properties}

Different vocabularies express the same idea with different predicates. Rather than
repeating a long alternation in every template query, map a name once:

```toml
[rdf.magic_properties]
label = "rdfs:label|skos:prefLabel|schema:name|dct:title|dc:title|rico:title|rico:name"
description = "rdfs:comment|schema:description|dct:description|dc:description"
```

`label` and `description` also drive the server's **single best value** per
resource: the page title, the page subtitle and the label of every IRI shown in
a table. Their alternatives are ranked language first (page language, then the
`languages` above in order, `""` = untagged, then any other), then by the order
written here, so each must be a single predicate. `label` is also Graph
Explorer's label property. Without a `label` entry a built-in default with the
same value applies.

Template queries can then write `visoto:description`, which is expanded to the
configured path wrapped in parentheses before the query is sent. Any prefixes used in
the path are declared automatically.

```sparql
SELECT ?description WHERE { ?? visoto:description ?description }
```

The key `dispLang` is reserved and cannot be used as a magic property name.

An endpoint can replace single entries for itself. Fedlex needs this when `label`
contains `foaf:name`: the firewall in front of it refuses every request that contains
the FOAF namespace, so no label would resolve.

```toml
[[application.sparqlEndpoints]]
name = "Fedlex"
slug = "fedlex"
magic_properties = { label = "skos:prefLabel|rdfs:label|dct:title|jolux:title|jolux:eventTitle" }
```

A shorter list also makes label queries cheaper, and the endpoint's own title
properties (`jolux:title` above) can join it.

---

## `[[ontologies]]`

Each block defines a well-known ontology offered for one-click import in the Upload
dialog. Fetching one loads it into the given named graph on the active endpoint.

| Field | Type | Description |
|---|---|---|
| `name` | string | Short display label (e.g. `"SKOS"`). |
| `url` | string | Canonical ontology URL to fetch. |
| `graph` | string | Target named graph URI to load it into. |
| `namespace` | string | Optional. The vocabulary's namespace IRI. When the fetched data declares no `owl:Ontology`, the upload declares this IRI as one (inside the graph, marked with an `rdfs:comment`) so the vocabulary appears on the Ontologies page. Without it the namespace is derived from the declared classes and properties. Use the namespace, not the download URL: the Ontologies page counts terms by IRI prefix. |

```toml
[[ontologies]]
name  = "SKOS"
url   = "http://www.w3.org/2004/02/skos/core#"
graph = "urn:ontology:w3/skos"
namespace = "http://www.w3.org/2004/02/skos/core#"
```

Writing to a graph requires the active endpoint to have `access_token` or
`username`/`password` configured.

---

## `[ai]` — Chat models {#ai}

The models the chat assistant offers and the AI providers they run on. Only a
model's `id` reaches the browser; `api_model`, URLs and keys stay on the
server. Without an `[ai]` section the chat works as before: `gemini_api_key`
becomes the default Gemini model, and a user's own Anthropic key (commercial
edition) runs Claude Opus.

### `[ai.providers.<name>]`

| Field | Type | Default | Description |
|---|---|---|---|
| `adapter` | string | — | Wire format: `anthropic` (Messages API), `openai-responses` (OpenAI's Responses API — use it for OpenAI's own models: Chat Completions refuses tools on reasoning models), `openai` (OpenAI-compatible Chat Completions — Mistral, Infomaniak, self-hosted vLLM, …) or `gemini` (Gemini's native API). |
| `base_url` | string | provider's API | API root, e.g. `https://api.openai.com/v1`. **Required** for `openai`. |
| `key` | string | — | Instance key, usually `"${ENV_VAR}"`. Needed only if an `instance` model uses this provider. Never serialized. |
| `byo` | bool | `false` | Users may store their own key for this provider (commercial edition; ignored by the open-source build). |

`<name>` is lowercase letters, digits and dashes.

### `[[ai.models]]`

| Field | Type | Default | Description |
|---|---|---|---|
| `id` | string | — | Stable slug, the only identifier the browser sees. |
| `provider` | string | — | A `<name>` from `[ai.providers]`. |
| `api_model` | string | — | The provider's model name, e.g. `claude-haiku-5-5`. |
| `label` | string | `id` | Shown in the model picker; may carry a hint ("Claude Haiku — fast, cheap"). |
| `instance` | bool | `false` | The instance key may pay for this model. |
| `premium` | bool | `false` | Instance use needs the premium plan (commercial edition). |
| `default` | bool | `false` | The instance default: exactly one as soon as any model is `instance`, and it must be `instance` and not `premium`. Without instance models the chat only runs on users' own keys. |
| `tools` | bool | `true` | Whether the model gets the Visoto MCP tools. Set `false` for a model that handles tool calls badly. |

Startup fails on an unknown adapter or provider, a duplicate `id`, a missing
or invalid default, an `instance` model whose provider has no `key`, or a model
nobody could use (not `instance` and its provider not `byo`).

`./scripts/check-models.py` reports configured models that are outdated, retired
or silently redirected by their provider.

```toml
[ai.providers.gemini]
adapter = "gemini"
key     = "${GEMINI_API_KEY}"

[ai.providers.anthropic]
adapter = "anthropic"
byo     = true

[ai.providers.openai]
adapter = "openai-responses"
byo     = true

[[ai.models]]
id        = "gemini-flash"
provider  = "gemini"
api_model = "gemini-3.5-flash-lite"
label     = "Gemini Flash — fast"
instance  = true
default   = true

[[ai.models]]
id        = "claude-haiku"
provider  = "anthropic"
api_model = "claude-haiku-5-5"
label     = "Claude Haiku — fast, cheap"
```

#### Tiers

How much work one question may cost follows from who pays; there is nothing to
configure (`internal/chat/tier.go`). Both tiers search the whole endpoint with
the same prompt.

| | Basic | Full |
|---|---|---|
| Used for | non-premium `instance` models | `premium` models and users' own keys |
| Model turns per question | 8 | 16 |
| Prompt tokens per question | 60,000 | 250,000 |
| Size of one tool result | 6 KB | 16 KB |
| Earlier messages sent along | 6 | 12 |
| Reasoning effort (Anthropic) | low | medium |

`tests/otto/` measures answers, tokens and cost per model.

> The chat sidebar shows a model picker as soon as a visitor can use more than
> one model: non-premium `instance` models for everyone; premium ones and
> every model of a `byo` provider they stored a key for in the commercial
> edition. A choice the visitor may not use falls back to the default, with a
> notice under the answer.

---

## `[mcp]`

| Field | Type | Default | Description |
|---|---|---|---|
| `port` | integer | `8070` | Currently unused. The MCP server is embedded in the main application and served at `/mcp` on the same port as the web UI. |

---

## `[logging]`

| Field | Type | Default | Description |
|---|---|---|---|
| `level` | string | `"INFO"` | Log verbosity: `DEBUG`, `INFO`, `WARN`, `ERROR`. Use `DEBUG` during development to see SPARQL queries and template resolution details. |
| `format` | string | `"text"` | Log format: `"text"` (human-readable) or `"json"` (structured, suitable for log aggregators like Loki or Datadog). |
| `output` | string | `"stdout"` | Log destination: `"stdout"`, `"stderr"`, or a file path (e.g., `"./logs/visoto.log"`). |

---

## Environment Variables {#environment-variables}

Two environment variables are recognized at runtime:

| Variable | Values | Description |
|---|---|---|
| `PORT` | `1`–`65535` | Overrides `application.port`. Lets a second instance run on a different port without editing the config. An out-of-range or non-numeric value is a startup error. |
| `GIN_MODE` | `debug`, `release`, `test` | Controls Gin framework verbosity. Set to `release` in production to suppress per-request debug output. The Docker Compose file sets this automatically. |

Example:
```sh
PORT=8061 GIN_MODE=release go run ./cmd/visoto/
```

> **Note:** the `PORT` override is applied at the *end* of `config.Load()`. If the
> config file fails to parse, `Load` returns before reaching it and the server falls
> back to the code default port — silently ignoring `PORT`. If a `PORT=…` run binds
> an unexpected port, look for `config loaded successfully` in the startup log.
