# Architecture Overview

## Overview

Visoto is a stateless Go web server that sits between a browser and a remote SPARQL triple store. Given an RDF resource IRI, it selects the best-matching Go HTML template, executes the SPARQL queries embedded in that template server-side (in parallel), and returns rendered HTML. There is no local database — all data lives in the configured SPARQL endpoint.

## System Diagram

```
                     ┌─────────────────────────────┐
                     │           Browser           │
                     └──────────────┬──────────────┘
                                    │ HTTPS
                     ┌──────────────▼──────────────┐
                     │     Caddy (reverse proxy)   │
                     │  :80 → redirect to HTTPS    │
                     │  :443 → auto Let's Encrypt  │
                     └──────────────┬──────────────┘
                                    │ HTTP
                     ┌──────────────▼──────────────┐
                     │        Visoto (Go)          │
                     │        port 8060            │
                     └──────────────┬──────────────┘
                                    │ HTTPS (SPARQL over HTTP)
                     ┌──────────────▼──────────────┐
                     │   SPARQL Endpoint (remote)  │
                     │  e.g. ld.admin.ch/query/    │
                     └─────────────────────────────┘
```

Caddy is for production deployments and can be ommitted for local development — you can hit Visoto directly on port 8060.

## Request Lifecycle

This is what happens when a browser requests `/resource?iri=<IRI>`:

1. **Gin router** receives the request and decodes the IRI from the `iri` query parameter. (Legacy `/resource/<IRI>` path URLs are 301-redirected to this form.)

2. **`resource.New()`** normalizes the IRI, computes its shortened (prefixed) form using the configured RDF prefixes (e.g., `http://www.w3.org/2004/02/skos/core#Concept` → `skos:Concept`).

3. **`resource.ResolveTemplate()`** walks a 5-tier lookup to find the best template:
   - Direct IRI match in `templates/classes/` (short then full IRI)
   - Direct IRI match in `templates/instances/` (short then full IRI)
   - Query SPARQL for `rdf:type`; sorted by `type_priority`; match each type in `templates/instances/`
   - Detect class vs. instance; use `templates/classes/default.html` or `templates/instances/default.html`
   - Hard fallback: `templates/pages/resource.html`

4. **`preprocessor.ProcessTemplateFile()`** reads the selected template file, extracts all `<sparql-query>` custom elements, executes their SPARQL queries in parallel against the configured endpoint, and stores results in a `TemplateData.QueryResults` map keyed by query `id`.

5. **`c.HTML()`** renders the Go template with the populated `TemplateData` struct and returns the HTML response.

For non-resource pages (search, monitoring, home), the lifecycle is simpler: the Gin handler directly renders a page template with minimal or no SPARQL queries.

## Key Packages

| Package | Description |
|---|---|
| `cmd/visoto` | Entry point: calls `app.Main` |
| `app` | The server (public package): config loading, Gin router setup, all HTTP handler functions |
| `internal/config` | TOML config parsing; defines `Config` and `SparqlEndpoint` structs |
| `internal/resource` | IRI normalization, template resolution (5-tier lookup), icon resolution |
| `internal/parser` | Template file parsing, `<sparql-query>` element extraction, parallel SPARQL pre-execution; defines the `TemplateData` struct |
| `internal/sparql` | SPARQL query execution over HTTP; defines `QueryResult` and `Binding` types |
| `internal/templates` | Go template loading, layout+component composition at startup, custom template func map |
| `internal/search` | Full-text search handler (issues SPARQL queries to the endpoint) |
| `internal/facet` | Builds `FILTER EXISTS` clauses and value/count queries for faceted search |
| `internal/upload` | RDF upload (file or URL) and named-graph listing/deletion |
| `internal/export` | Named-graph export, with per-store strategies (GraphDB, Graph Store Protocol, `CONSTRUCT`) |
| `internal/monitor` | SPARQL endpoint health polling, response-time history in a SQLite DB under `./data/` |
| `internal/classstats` | Daily class-instance counts per endpoint (`class_stats`), history in `./data/classstats.db`; serves the GE class tree, `/monitoring`, MCP and `/metrics` |
| `internal/chat` | Otto, the assistant (`/api/chat`): prompt, tiers, model adapters. Each question is a loop of model turns over the tools of `internal/mcp`, pinned to the page's endpoint |
| `internal/knowledge` | What Otto and MCP clients know beforehand: the Visoto handbook (`help.md`) and a data guide per endpoint (`guides/<slug or tag>.md`) |
| `internal/mcp` | Model Context Protocol server (embedded at `/mcp` on the main port) |
| `internal/logger` | Structured `slog` logger wrapper |
| `internal/cache` | In-process caching of query results and labels |
| `internal/column` | `<sparql-column>` declarations: column building, formatting, filters |
| `internal/tree` | Hierarchy tree queries and their validation |
| `internal/i18n` | UI message catalogs (go-i18n v2), loaded from `./locales` |
| `internal/lang` | Language negotiation and the configured language set |
| `internal/icon` | Resource icon resolution |

## Template System

Templates live in the `templates/` directory. Each template is a Go HTML template file that may embed SPARQL queries using `<sparql-query id="...">` custom elements. The `??` token inside a query is substituted with the current resource IRI before execution. Query results are available in the template as `.QueryResults.<id>`.

The template loader (`internal/templates`) composes each page template with the shared layout files at startup. Templates are cached in memory. In Gin's debug mode (the default) the server checks the template files on each request and reloads them all when one was added, changed or removed (`app/template_reload.go`); with `GIN_MODE=release` a restart is required.

See [docs/templating.md](templating.md) for the full authoring guide.

## Data Persistence

Persistence happens at two levels:

**Server-side (`./data/`):** SPARQL endpoint monitoring history is written to a SQLite database (`monitoring.db`, via the pure-Go `modernc.org/sqlite` driver, so no cgo), alongside `monitoring_enabled.json` holding the on/off state, and the daily class-instance counts (`classstats.db`, kept indefinitely — a few hundred rows per endpoint and day). The directory is created automatically on startup. Everything else on the server is stateless — all RDF data lives in the remote SPARQL endpoint.

**Browser-side:** Several UI preferences are stored locally in the browser so they survive page navigation and reloads.

*Cookie (read server-side on entry pages only):*

| Key | Description |
|---|---|
| `selectedEndpoint` | The **slug** of the currently selected SPARQL endpoint. Set by the client when the user switches endpoints; never written by the server. |

The cookie is deliberately **not** consulted on every request. Routes whose responses
are shared by the HTTP cache — `/resource` and all `/api/*` fragments — resolve their
endpoint purely from the `?endpoint=<slug>` URL parameter, so a cached response is a
pure function of its URL. Reading a per-user cookie on those routes would let one
user's endpoint choice be cached and served to another. Only uncached entry pages
(`/`, `/search`, the static `/<page>.html` routes) fall back to the cookie when the
URL carries no slug.

Both behaviours come from the same `resolveEndpoint(useCookie bool)` middleware in
`app/server.go`, applied as `epFromURL` or `epFromURLOrCookie` per route.

*`localStorage` (client-side only):*

| Key | Description |
|---|---|
| `bs-theme` | Dark/light mode preference (`"dark"` or `"light"`). |
| `visoto-bookmarks` | Bookmarked resource IRIs with labels, reorderable in the sidebar. |
| `visoto-sidebar-tab` | Last active sidebar tab. |
| `rightSidebarOpen` | Whether the right sidebar panel is open. |
| `rightSidebarWidth` | Saved pixel width of the right sidebar after resizing. |
| `visoto-otto-<slug>` | The conversation with Otto, one per endpoint. |
| `vs-property-columns:<endpoint>:<class>:<id>` | Columns the user picked in a `propertyTable`. Absent while the default columns are shown. |
| `tabulator-groupby-<id>` | Last selected group-by column for each `sparqlTable` instance. |
| `flow-height-<id>` | Saved height for each `sparqlFlow` diagram card. |
| `flow-direction-<id>` | Saved flow direction (`"LR"`/`"TD"`/`"RL"`/`"BT"`) for each `sparqlFlow` diagram. |

## Authentication and Security

Visoto has no built-in authentication. It is designed to be placed behind a reverse proxy (Caddy in production) that handles TLS termination. Rate limiting is applied at the Caddy layer.

If a SPARQL endpoint requires credentials for write operations (upload, graph
deletion), configure them per endpoint with `access_token`, or `username` /
`password` — see [Named Endpoints](configuration.md#named-endpoints). Read-only
queries are issued unauthenticated.

The URL mode of `/api/upload` refuses to fetch from loopback, private and link-local
addresses as an SSRF guard. Override with `allow_private_upload_urls` in local test
environments only.

### Extension points

The open-source build allows every request. The `app` package exposes the seams
an edition with user accounts plugs into (`app.Main(plugins...)`):

- **Route table.** Every route is registered through `routeTable` with an
  `access.Action` — `public`, `browse`, `sparql`, `upload`, `admin`,
  `signed-in` — and gets a guard in front of its handler that asks the
  `Authorizer` (default: allow all). `TestEveryRouteDeclaresAccess` fails on a
  route registered any other way.
- **Shared cache.** A response an anonymous visitor could not get is sent
  `private, no-store`, so it never enters Souin. Pages the cache may store list
  only the stores an anonymous visitor may browse; JSON listings are filtered
  per caller (`visibleEndpoints`, `listable`). MCP tools ask the authorizer for
  the store their `endpoint` argument names.
- **`/_auth/check`** answers Caddy's `forward_auth`: it replays the original
  request through the router in check-only mode (resolvers and guard, no
  handler) and returns 204 or 403.
- **Chat credentials.** `Host.SetChatCredentials` lets an edition hand the chat
  a caller's own AI key: when it returns an Anthropic key for the request, the
  chat answers with Claude (`claude-opus-5-6`, `internal/chat/anthropic.go`) on
  that key instead of the instance's Gemini key. That file is a small client
  over the Messages API, not the official SDK, whose generated package needs
  ~2.3 GB of RAM to compile and stalled image builds on the production host.
  It sends only the caller's key.
- **Assets.** An edition replaces `templates/layout/extensions.html` (empty
  `extensionHead` / `extensionUserTrigger` / `extensionUserMenuTop` /
  `extensionUserMenuBottom` / `extensionHelpMenu` / `extensionFooterLinks` /
  `extensionScripts` slots) and adds
  catalogs under `locales/<edition>/<code>.toml`, which are merged over the
  core's, by layering its asset directories over the core's at build time.

## Configuration Flow

```
visoto.config (TOML)
       │
       ▼
internal/config.Load()
       │
       ▼
Config struct (passed to all handlers at startup)
       │
       ├── HTTP handlers (Gin)
       ├── SPARQL preprocessor
       ├── Template resolver
       └── Endpoint monitor
```

Configuration is loaded once at startup. There is no runtime config reload — restart the server to apply changes.

See [docs/configuration.md](configuration.md) for the full field reference.
