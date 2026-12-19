# MCP tools accept any URL as `endpoint`: server-side request forgery

**Status:** Open — fix in PR #67 (`fix/mcp-endpoint-ssrf`)
**Severity:** High on an instance whose `/mcp` is open (core's `access.AllowAll`); Medium where `/mcp` needs a sign-in (commercial, MCP OAuth), because any account holder can still use it.
**Component:** `internal/sparql/query.go` (`resolveEndpoint`, `querySparqlEndpoint`), `internal/mcp/tools.go`
**Routes:** `POST /mcp` (every tool with an `endpoint` argument), and the chat, which calls the same tools in-process
**Found:** 2026-12-19, `/maintenance audit`

## Problem

`Preprocessor.resolveEndpoint` maps a configured name to its URL and otherwise
returns the input unchanged:

```go
return endpointAttr // direct URL provided in query attribute (e.g., endpoint="https://dbpedia.org/sparql")
```

That fallback was written for the `endpoint="…"` attribute in templates, which
operators control. The MCP tools pass their caller-supplied `endpoint` argument
through the same function. The `run_sparql_query` tool description even
advertises it: "Endpoint name (e.g. 'LINDAS prod') or full URL". None of the
SSRF guards in `internal/upload` (scheme allow-list, private and loopback
blocking at dial time) apply on this path.

## Proven reachable

On a local build of `main`, one `tools/call` sent to `/mcp` with no sign-in:

```json
{"name":"run_sparql_query","arguments":{"query":"SELECT * {} LIMIT 1","endpoint":"http://127.0.0.1:8099/internal-admin"}}
```

The listener on 127.0.0.1:8099 received
`POST /internal-admin` with the body `format=…&query=SELECT+*+{}+LIMIT+1`, and the
tool result returned its status line: `"error": "HTTP error: 418 418 I'm a Teapot"`.

What the caller gets:

- **A request from the server to any host and port**, including loopback, the
  Docker network (`qlever`, `caddy`, …) and link-local addresses. The method is
  always POST with a form body whose `query` value the caller controls.
- **An oracle.** The status code and reason come back, and so does a JSON
  parse error when the body is not SPARQL JSON. That is enough to scan internal
  ports.
- **Denial of service.** The shared client is `&http.Client{}` with no timeout,
  and `toolContext.run` drops the caller's `ctx` (it calls `ExecuteQuery`, which
  uses `context.Background()`). A target that never responds holds a goroutine
  and a connection indefinitely. A 200 response with an endless body is read in
  full by `io.ReadAll` with no limit, which can exhaust memory.

Not leaked: endpoint credentials. `querySparqlEndpoint` never calls
`ApplyAuth`, so no `Authorization` header goes out, even for a configured
endpoint.

The chat reaches the same code. A prompt injection in RDF data shown to the
model could steer `endpoint` the same way.

## Fix (estimated half a day)

1. Have MCP resolve `endpoint` only against configured endpoints (slug or
   name) and return a tool error for anything else. No template uses an
   `endpoint="http…"` attribute (checked 2026-12-19), so the URL fallback in
   `resolveEndpoint` can simply be removed.
2. Give the shared client a timeout, or pass a deadline-bearing context, and
   pass `ctx` from `toolContext.run` through to `ExecuteQueryWithContext`. The
   chat's 60 s `chatToolTimeout` is silently lost today.
3. Wrap the body in `io.LimitReader` in `querySparqlEndpoint`, matching the 
   `maxResponseBytes` limit the browser proxy already enforces.
4. Update the `endpoint` argument descriptions so the tools stop advertising
   "or full URL".

Test with a listener on 127.0.0.1, as above. After step 1 the tool must refuse
the URL without sending a request.
