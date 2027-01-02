# `static/openapi.yaml` is invalid YAML, so `/apiDocs.html` renders nothing

**Status:** Resolved 2026-12-21 (057e02a): the value is quoted. Parsing the spec with a real YAML parser in the tests is still open.
**Component:** OpenAPI spec (`static/openapi.yaml`)
**Routes:** `/apiDocs.html`
**Found:** 2026-12-19, `/maintenance cdn` (the Swagger UI bump surfaced it; not caused by it)

## Problem

[openapi.yaml:1248](static/openapi.yaml#L1248) has an unquoted `: ` inside a
plain scalar:

```yaml
        "401":
          description: The chat needs an account (`code: sign_in`, commercial edition).
```

YAML reads `code: sign_in` as a nested mapping and fails with "bad indentation
of a mapping entry (1248:56)". Swagger UI logs `YAMLException` to the console and
shows no operations at all. Introduced by af93bb4 (2026-12-01, chat model
picker), so the API docs page has been empty on `main` since then.

`TestOpenAPICoversRoutes` did not catch it: it reads the spec without parsing it
as YAML.

## Fix

Quote the value:

```yaml
          description: "The chat needs an account (`code: sign_in`, commercial edition)."
```

Verified in a browser with that one change: Swagger UI 5.36.0 renders all 38
operations, console clean.

Worth adding at the same time: make `app/openapi_test.go` parse the file with a
real YAML parser so a syntax error fails the suite rather than only the page.
