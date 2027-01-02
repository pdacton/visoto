# Maintenance Log

Ledger for the `maintenance` skill (`.claude/skills/maintenance/SKILL.md`).
Run `/maintenance cdn`, `/maintenance docs`, `/maintenance models` or
`/maintenance audit`.

Its job is to record **decisions**, especially deferrals, so a later sweep does
not re-propose something already considered and rejected. Append newest first.

## Standing deferrals

Do not re-flag these without new information. If you think one should change,
say what changed.

| Item | Decision | Reason |
|---|---|---|
| `xlsx@0.18.5` | Keep, do not bump or re-flag | Two CVEs, both in the spreadsheet *parser*. Nothing in Visoto parses a spreadsheet — the library only serves Tabulator's `download("xlsx")`, and the one file input accepts RDF only. Unreachable. Migration path documented above the tag in `base.html`. |
| SRI on the 3 JS-loader files | Not a maintenance task | `mermaid-init.js` cannot express `integrity` on a bare ES module import. `sparql-graph.js` / `schema-graph.js` build their script tag dynamically — adding it is a code change; propose via `audit`. |
| Major version bumps | Always deferred by default | The boot smoke test only proves the server starts. A Tabler/Tabulator major could break layout or tables silently. Needs a human with a browser. |
| `govulncheck` pinned in CI (v1.9.0 since 2026-10-14) | Keep pinned; bump only with the toolchain | `setup-go` sets `GOTOOLCHAIN=local`, so the scanner must build under the Go in `go.mod` (v1.8.0 needed Go >= 1.26, which is what held it at v1.7.0 while `go.mod` said 1.25). **Local runs can hide this** — an unpinned toolchain silently downloads a newer Go, so `@latest` passes locally and fails in CI. Verify with `GOTOOLCHAIN=go<go.mod version>`. |
| Gemini Helium, 4 Hydrogen, 3.6 / 3.8 Flash as the free chat default | Not usable on the free tier (2026-12-22) | 5 requests/min and 20/day against 15 and 500 for Flash-Lite; Otto spends 2-8 requests per question. Revisit if the limits rise or billing is set up. |

## Outstanding — found 2026-09-14, not yet actioned

Surfaced while auditing CLAUDE.md; none of these have been applied.

- **`mcp-go v0.58.0 → v1.0.0`** — major. Needs a changelog read and a test of
  the MCP tool surface.
- **`github.com/golang/protobuf`** — deprecated, pulled in transitively.
  Check whether anything still requires it or if it drops with another bump.
- ~~**Go toolchain**~~ **RESOLVED 2026-10-14** (`maintenance/go-1.27-2026-10-14`):
  `go 1.25.14 → 1.27.2` (matches the Dockerfile's `golang:1.27-alpine`),
  `govulncheck v1.7.0 → v1.9.0`, `golang.org/x/net v0.58.0 → v0.61.0`. CI had
  gone red on main: 12 reachable stdlib advisories (incl. two in
  `html/template`, fixed in 1.26.9) plus 5 reachable `x/net` ones (fixed in
  v0.60.0). Verified with `GOTOOLCHAIN=go1.27.2`: vet, tidy, build, tests, and
  govulncheck at 0 reachable.
- **`klauspost/compress v1.17.6 → v1.20.0`** — several majors behind,
  transitive.
- **graph-explorer 2.1.0 duplicated** in `sparql-graph.js:51` and
  `schema-graph.js:495`. Not a bug today (identical), but they can drift.
  Worth a shared constant.

## History

### 2026-12-22 — models (first run, by hand; the mode was added the same day)

- `gemini` (instance default): `gemini-3.1-flash-lite-preview` →
  `gemini-3.5-flash-lite`. The old id was retired in May and silently answered
  by `gemini-3.1-flash-lite`. Six LINDAS questions through Otto, two rounds:
  3.5 got 11 of 12 right, 3.1 got 4 of 11 (mostly timeouts).
- `claude-sonnet` and `claude-opus`: 5.5 → 5.6. **Untested**: no Anthropic key.
- Apertus checked, current. OpenAI models not checked: no key.

### 2026-12-19 — cdn (`/maintenance cdn`, branch `maintenance/cdn-2026-12-19`)

SRI recomputed for every bumped asset. The old hashes all matched what the CDN
serves for the old version, so they were correct before the bump. Two hashes did
not change because the file is byte-identical across versions
(`tabulator_bootstrap5.min.css`, highlight.js `default.min.css`).

| Library | Old → New | Files |
|---|---|---|
| `@tabler/core` | 1.6.1 → 1.8.4 | `base.html` ×3, `<html>` attribute, `tabler_overrides.css` |
| `tabulator-tables` | 6.6.1 → 6.7.1 | `base.html` ×2, comment in `tabulator_overrides.css` |
| `wunderbaum` | 0.14.1 → 0.15.0 | `base.html` ×2 |
| `@highlightjs/cdn-assets` | 11.12.0 → 11.13.0 | `base.html` ×2 |
| `lucide` | 1.57.0 → 1.94.0 | `base.html`, `app/testdata/lucide-icons.txt`, 10 icon renames |
| `chart.js` | 4.5.1 → 4.6.3 | `monitoring.html` |
| `swagger-ui-dist` | 5.33.3 → 5.36.0 | `apiDocs.html` ×2 |
| `pele` | 1.12.0 → 1.13.0 | `sparql-flow.js` |
| `elkjs` | 0.12.0 → 0.12.2 | `graph-kit.js` |

**Tabler 1.7 added `data-bs-navbar-position="combined"`.** This is official
support for a topbar plus a vertical sidebar, the layout the 1.5 override worked
around. The upstream hiding rule also gained a `:not([…=combined])`, which raised
its specificity above our override. Without a change, the 1.8 bump would have
hidden the sidebars again, exactly as the 1.5 bump did. Fix: `<html>` now carries
`combined` and the hand-written override is gone. The `:root` pin of
`--tblr-sidebar-width` to `--vs-sidebar-width` stays, because Tabler still
defaults it to 16rem. Verified at 1400px on four pages: sidebar `flex` 240×844 at
x=0, topbar `flex` full width, `.page-wrapper` at x=240.

**Lucide renamed icons; `tags.json` lost them.** In 1.94, 53 names dropped out of
the canonical list (`triangle-alert` → `triangle-exclamation-point`,
`circle-alert` → `circle-exclamation-point`, `bike` → `person-cycling`, …). The
old names still work as aliases in the UMD bundle, but the test checks canonical
names. Two were in use, in 10 places in total; all were switched to the new
names. Separately, `tags.json` (the old regeneration source) now omits every icon
that has no tags, so it under-reports. The list header now regenerates from
`icon-nodes.json`, which matched the 1.57 list byte for byte.

**wunderbaum 0.15** (a 0.x minor, where semver is not followed): derived color
variables (`--wb-hover-color`, …) are no longer declared on `:root`.
`wunderbaum_overrides.css` sets all of them explicitly, and its own `var(--wb-…)`
reads are sizes only, so nothing changed for us. Tree rendered on the
`rico:Record` class page.

Also verified in a browser with the cache cleared via CDP, with a clean console
on every page: Chart.js canvas on `/monitoring.html`; Tabulator tables with rows
on a resource page; the Pele flow on the Bern municipality page (6 SVGs); and the
elkjs hash (a wrong hash is blocked, the committed hash loads `ELK`).

**Found, pre-existing, not fixed here:** `/apiDocs.html` has rendered no
operations since af93bb4 (2026-12-01), because `static/openapi.yaml:1248` is
invalid YAML. Swagger 5.36 renders all 38 operations once that line is quoted.
See `.project/issues/openapi-yaml-invalid-api-docs-empty.md`.

**Already current:** htmx 2.0.11, chartjs-adapter-date-fns 3.0.0, graph-explorer
2.1.0. Mermaid and svg-pan-zoom are no longer pinned anywhere. `xlsx` stays per
the standing deferral.

**Skill file table is stale:** it misses `apiDocs.html` (swagger) and
`graph-kit.js` (elkjs). Fix in the next
`docs` run; the grep found them all.

**Deferred**

- **`htmx.org 2.0.11 → 4.0.0`**: still deferred, same reason as 2026-10-14.

### 2026-10-14 — cdn (`/maintenance cdn`, branch `maintenance/cdn-2026-10-14`)

Redo of the unmerged `maintenance/cdn-mermaid-12-2026-09-14` (PR #11, mermaid
12.0.0) against current `main`, plus every other library that moved since.
SRI recomputed for all seven `base.html` assets; every hash changed.

| Library | Old → New | Files |
|---|---|---|
| `@tabler/core` | 1.5.1 → 1.6.1 | `base.html` ×3 |
| `tabulator-tables` | 6.5.2 → 6.6.1 | `base.html` ×2, comment in `tabulator_overrides.css` |
| `htmx.org` | 2.0.10 → 2.0.11 | `base.html` |
| `lucide` | 1.46.0 → 1.57.0 | `base.html` |
| `mermaid` | 11.17.2 → 12.2.0 | `mermaid-init.js` |
| `@mermaid-js/layout-elk` | 0.2.3 → 1.0.1 | `mermaid-init.js` |

**mermaid 12** — the PR #11 config change carried over unchanged
(`flowchart.defaultRenderer` → top-level `layout: 'elk'`, `look: 'classic'` pinned
against the new `neo` default). 12.1 turns on `elk.orientFeedbackEdges` by default,
which reroutes edges that feed back into a subgraph; accepted as the new default.
Verified against a `main` baseline on the Bern municipality page: same 5 nodes /
6 edges, same layout, nodes marginally wider.

**Tabler 1.6** — checked against the upgrade notes. The dual-navbar selector that
`tabler_overrides.css` undoes is byte-identical in 1.6.1, so the override still
applies; sidebar/topbar/wrapper asserted visible with a 240px offset. The new
`neutral` default gray does not reach us — `<html>` pins `data-bs-theme-base="zinc"`.
`--tblr-*-rgb` and the `tabler.tabler` namespace are deprecated but unused here.

Already current: wunderbaum, highlight.js, svg-pan-zoom, chart.js,
chartjs-adapter-date-fns, graph-explorer 2.1.0, elkjs 0.12.0. The skill's file
table is stale: graph-explorer is now pinned once in `ge-adapter.js`, and
`graph-kit.js` pins elkjs — the grep found both.

Also fixed: `internal/classstats/trend.go` was not gofmt-clean on `main` (e22a2aa),
so CI's gofmt step was red regardless of this branch. Whitespace-only, own commit.

**Deferred**

- **`htmx.org 2.0.11 → 4.0.0`** — major, released 2026-08-28. htmx 4 changes
  attribute inheritance and the event model; every `hx-*` fragment, the
  `htmx:configRequest` set-scope hook and the async tables would need a browser
  pass. https://github.com/bigskysoftware/htmx/releases/tag/v4.0.0

### 2026-09-15 — audit (`/maintenance audit`)

Report-only. No code changed; three findings written to `.project/issues/`.

**New security findings:**

- **[HIGH] SPARQL injection on `/api/export-graphs`** —
  `export-graphs-sparql-injection.md`. `?graph=` flows unvalidated into
  `fmt.Sprintf("... GRAPH <%s> ...")` in `internal/export/construct.go:45`; a
  `>` escapes the IRIREF term. Unauthenticated. **Proven against a running
  instance:** a `>`-bearing value returns HTTP 200 where broken syntax gives
  400, so the term is escaped and the tail parses. Reliable exfiltration is
  engine-dependent (could not land a triple-leaking payload on the *cached*
  LINDAS parser in the time available), but the primitive is present, and
  write-credentialed endpoints run the injected query authenticated. Fix is the
  one the codebase already has everywhere else: `sparql.IRITerm` / `ValidateIRI`
  at the boundary. Also audit the `graphdb`/`gsp` export providers for the same
  splicing.

- **[MEDIUM] URL-mode upload: no timeout / size limit / rebinding guard** —
  `upload-fetch-no-timeout-or-size-limit.md`. The SSRF guard itself is sound
  (scheme allow-list, private-IP block, redirect re-validation). But
  `fetchRemoteURL`'s `http.Client` has no `Timeout`, the fetched body streams to
  the endpoint with no `io.LimitReader`, and validate-then-fetch resolves DNS
  twice (rebinding TOCTOU). Unauthenticated `POST /api/upload`. Grouped: same 40
  lines, same "checks the URL not the transfer" class.

**Dependency / toolchain** — `dependency-toolchain-audit-2026-09-15.md`, updating
the 2026-09-14 backlog:

- **govulncheck**: 0 reachable. The 3 `x/crypto` module findings confirmed
  unreachable (nothing imports ssh/openpgp; enters via gin -> validator ->
  sha3).
- **mcp-go v0.58.0 -> v1.0.0 is now actionable** — deferral lifted. Compiled
  against v1.0.0: `go build ./...` clean, `go test ./...` all 16 packages pass.
  The major does not break our tool surface. Recommend bumping (Dependabot will
  likely open it); exercise the live MCP tools once after merge.
- **`golang/protobuf`** and **`klauspost/compress`** reclassified
  **non-actionable**: protobuf is google.golang.org/protobuf's compat shim;
  compress is gin/binding -> mongo-driver bson. Neither is ours. Stop
  re-flagging both.
- **Go toolchain 1.25.14 -> 1.27.1** (two minors behind). Worth a dedicated PR
  that also unpins `govulncheck` from v1.7.0; re-verify with `GOTOOLCHAIN=go<new>`.

Clean surfaces confirmed (recorded so the next audit skips them): the `??` ->
`<iri>` path (`SubstituteEntity` validates), resource-IRI intake
(`resource.go:60`), `namedGraphsQuery` (inline guard), and cache correctness —
every cacheable route uses `resolveEndpoint(false)` / `resolveQueryLang`
(URL-pure, `markURLPure` asserts it); only uncached entry pages read the cookie.

### 2026-09-14 — cdn (`/maintenance cdn`, branch `maintenance/cdn-2026-09-14`)

Bumped, with SRI recomputed and verified against the bytes the CDN actually
serves:

| Library | Old → New | Files |
|---|---|---|
| `@tabler/core` | 1.4.0 → 1.5.1 | `base.html` ×3 (tabler.css, tabler-themes.min.css, tabler.js) |
| `lucide` | 1.37.0 → 1.46.0 | `base.html` ×1 |

Verified in a browser with the cache hard-cleared via CDP: all four assets load
past SRI validation (a stale hash fails closed and would have blocked them),
`window.lucide` is live with 79 icons rendered, Tabler CSS applies, and a
Tabulator table renders 10 rows / 11 columns with header and body sharing an
x-origin — the known misalignment symptom is absent. Graph Explorer still mounts.
Console clean on all three pages.

Already current, no action: tabulator-tables 6.5.2, wunderbaum 0.14.1,
highlight.js 11.12.0, htmx 2.0.10, svg-pan-zoom 3.6.2, chart.js 4.5.1,
chartjs-adapter-date-fns 3.0.0, graph-explorer 2.1.0.

**Tabler 1.5 upgrade guide reviewed** (https://docs.tabler.io/ui/getting-started/upgrade
— supplied by the user mid-run; 1.5 carries real breaking changes that the version
number alone does not advertise). Checked each against the codebase:

| Breaking change | Status here |
|---|---|
| Bootstrap now bundled; remove a separate `bootstrap.bundle.min.js` | Not affected — `base.html` never loaded one, so no double-initialisation |
| `window.bootstrap.X` → `window.tabler.X` | Already compliant everywhere except one pre-existing bug, below |
| `data-bs-*` → `data-tblr-*` | Optional; both prefixes work. Left alone |
| `.badges-list`/`.tags-list`/`.markdown` renamed | Not used |
| `dist/libs` direct file paths moved | Not used |
| Separate RTL stylesheet dropped | Not used |
| Sass variable/`@use` changes | Not applicable — CDN build, no Sass compilation |

The one finding, **pre-existing and not caused by this bump**:
`static/js/search.js:57` calls a bare `new bootstrap.Collapse(...)`. `window.bootstrap`
has never existed on this site (Tabler exposes `window.tabler.bootstrap`, as the rest
of the codebase already uses and as comments in `sparql-graph.js` / `schema-graph.js`
explicitly warn). Confirmed in-browser: `ReferenceError: bootstrap is not defined`.
Dates to 4d8af01 (2026-01-16), so 1.4 was equally broken. Reachable only on `/search`
loaded with a filter pre-selected, where the advanced-filter accordion then fails to
auto-expand. Logged as `.project/issues/search-js-uses-bare-bootstrap-global.md`
rather than fixed here — `cdn` mode does not carry code changes.

**Tabler 1.5 hid both sidebars — found by the user, fixed in this branch.**
The bump shipped a layout regression that every automated check passed over.
1.5 assumes a page has *either* a horizontal navbar *or* a vertical one, and
ships a mutually exclusive pair of rules keyed off `data-bs-navbar-position`
on `<html>`:

| State | Effect |
|---|---|
| attribute absent | `> .navbar-vertical { display: none }` — both sidebars vanish |
| attribute set to `vertical` | hides the horizontal navbar — the topbar vanishes |

Visoto has both, as siblings inside `.page`, which is the one combination
neither branch allows. Setting the attribute is NOT the fix — verified, it just
swaps which element disappears. The branch that applies to us is undone in
`tabler_overrides.css`, scoped to Tabler's exact selector so the mobile overlay
and `d-print-none` keep working. The same selector also zeroes
`--tblr-sidebar-width`, so both properties are restored.

Separately, 1.5 introduced `--tblr-sidebar-width: 16rem` (256px) where 1.4
declared no sidebar width at all — 240px was intrinsic from content. Left alone
this sized the sidebar 16px wider than every offset derived from
`--vs-sidebar-width`. Tabler's variable is now pinned to ours, keeping one name
for the width.

**Testing lesson — the important one.** Every check in this sweep passed while
the site was visibly broken. They asserted that things *existed* (`window.lucide`
is an object, 79 SVGs, a Tabulator table has rows) and never that a layout
element was *visible*. `display: none` on a fixed-position sidebar does not throw,
does not log, and does not change any of those signals; `.page-wrapper` kept its
240px margin, so the page even looked deliberately laid out. A screenshot from
the user is what surfaced it. **After a CSS-framework bump, assert computed
`display` and a non-zero bounding box on the major layout containers — sidebar,
topbar, content — and check the content gutter is zero.** A library that "loads"
proves nothing about layout.

**Deferred**

- **`mermaid 11.17.2 → 12.0.0` + `@mermaid-js/layout-elk 0.2.3 → 1.0.0`** —
  both major, and a coupled pair: layout-elk 1.0 targets mermaid 12, so they
  move together or not at all. Both are bare ES module imports in
  `mermaid-init.js` with no SRI, so a break shows up only as a diagram that
  silently fails to render. Needs a human loading a page with a mermaid
  diagram. Changelog: https://github.com/mermaid-js/mermaid/releases

**Process note** — the skill's file table misses a sixth location:
`static/css/tabulator_overrides.css:3` names the Tabulator stylesheet it
overrides inside a comment. That one is documentation, not a loaded pin, so it
needs no SRI — but it will read as wrong the moment Tabulator moves. The `grep`
in the skill is what caught this; keep trusting it over the table. (The table's
count of 13 pins in `base.html` is correct, all 13 carrying SRI.)

Also: the boot check bound 8060 on the first attempt because `PORT=8061` was
omitted. The user's own server happened to be down so nothing was displaced, and
the specific PID was killed rather than `pkill`. The startup log line is the
tell — always confirm `port=:8061` before testing.

### 2026-09-14 — docs (`/maintenance docs`, branch `maintenance/docs-2026-09-14`)

First run of the skill. Fixed: graph-explorer skill CDN 1.3.0 → 2.1.0 and its
dead `templates/pages/ontodia.html` paths; the reference doc's stale label-property
snippet; `/ontodia` in the sparqlGraph partial comment; `./data/` described as JSON
time-series when monitoring moved to SQLite (architecture.md + CLAUDE.md); six
`internal/` packages missing from the README and architecture package tables; two
missing README routes (`cube-table`, `lazy-tree`) plus a `?src=` note that split the
route table and over-claimed (cube-table is exempt); `search_provider` listing four
of six backends in the example and configuration.md; `allow_private_upload_urls`
absent from the example; `sparqlCube` undocumented in the authoring guide.

Checked and found correct, no change needed:
- `docs/templating.md` on `<sparql-facet>` — already describes it as a retired
  element kept only so a leftover fails at startup. The parser still recognises it
  for exactly that reason; it is not a live tag and the doc does not claim it is.
- `Bicycle.svg` / `custom-icon.svg` in the icon and graph-explorer skills —
  illustrative examples in commands, not paths that must exist.
- `/api/x` and `/p` — test-only routes in `*_test.go`, correctly absent from the
  README.

Process note: the pre-flight clean-tree check fired on this run because the skill
and CLAUDE.md were still uncommitted. Committing the setup first, then branching,
kept the setup and the sweep as two reviewable diffs. Worth repeating.


### 2026-09-14 — docs (manual, pre-skill)

Rewrote `CLAUDE.md` against the codebase. Corrected: Graph Explorer 1.3.0 →
2.1.0; removed the reference to the deleted `templates/pages/ontodia.html`;
"no environment variables" → `PORT` overrides the config port; default endpoint
is `cached.lindas.admin.ch`, not `ld.admin.ch`; templates *define blocks*
rather than extend a layout. Added the `<sparql-*>` tag language, the i18n
requirement, the no-inline-JS rule and a pointer to `docs/templating.md`.

`govulncheck` run: 0 vulnerabilities reachable from this code; 3 in required
modules that are not called.

Not checked this pass: `docs/*.md` beyond `templating.md`, `README.md`,
`visoto.config.example`, and the five `SKILL.md` files. All covered by the
`/maintenance docs` run above, which fixed the `graph-explorer` skill's stale
CDN version among the rest.
