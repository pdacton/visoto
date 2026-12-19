# SPARQL proxy read-only guard ends comments only at `\n`, not `\r`

**Status:** Open — fix in PR #68 (`fix/sparqlproxy-cr-comment`)
**Severity:** Low. Hardening; the bypass is not exploitable against QLever (tested).
**Component:** `internal/sparqlproxy/query.go` (`stripComments`)
**Routes:** `POST /api/sparql`
**Found:** 2026-12-19, `/maintenance audit`

## Problem

`stripComments` treats `#` as running to the next `\n`. The SPARQL grammar ends
a comment at either `\n` or `\r`. So the guard can see a different leading
keyword from the one the endpoint sees:

```
# a\rINSERT DATA { <urn:s> <urn:p> '''\nSELECT * {} ''' }
```

The guard strips everything up to the `\n`, sees `SELECT`, and
`IsReadOnlyQuery` returns true. A spec-compliant parser ends the comment at
`\r` and sees a valid `INSERT DATA` whose literal contains the text
`SELECT * {}`. The proxy then forwards it with the endpoint's credentials.
This was verified with a throwaway test against `leadingKeyword`.

## Why it is not exploitable today

The proxy always sends `Content-Type: application/sparql-query`. QLever picks
the operation type from the content type (`SparqlProtocol.cpp`, `parsePOST`)
and parses the body as a query only. Against the local QLever container with a
valid access token, the payload above returned
`400 Invalid SPARQL query: … mismatched input 'INSERT'`, and an ASK confirmed
nothing was written. GraphDB and Fuseki also treat `application/sparql-query`
as a query. The guard is the second of two defences, not the only one.

It would matter for an endpoint that accepts an update on its query path.

## Fix (estimated under an hour)

In `stripComments`, stop the comment at `\r` as well as `\n` and keep that
character. Add a case to `query_test.go` using the payload above, which must
then be refused.
