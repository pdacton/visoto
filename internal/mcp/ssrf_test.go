package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

// sparqlStub answers every request with an empty SPARQL result and counts hits.
func sparqlStub(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"head":{"vars":[]},"results":{"bindings":[]}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// TestEndpointArgumentIsNeverAnArbitraryURL guards against SSRF: an endpoint
// argument that names no configured endpoint must be refused before any
// request leaves the server, while a slug or name reaches its configured URL.
func TestEndpointArgumentIsNeverAnArbitraryURL(t *testing.T) {
	configured, configuredHits := sparqlStub(t)
	outside, outsideHits := sparqlStub(t)

	cfg := &config.Config{Application: config.ApplicationConfig{
		SparqlEndpoint: configured.URL,
		SparqlEndpoints: []config.SparqlEndpoint{
			{Name: "Configured", Slug: "configured", URL: configured.URL, Default: true},
		},
	}}
	tc := &toolContext{
		cfg: cfg,
		preprocessor: sparql.New(sparql.QueryInput{
			EndpointURL:    cfg.Application.SparqlEndpoint,
			NamedEndpoints: cfg.Application.GetNamedEndpointsMap(),
		}),
	}
	run := tc.guarded("sparql", tc.handleRunSPARQLQuery)
	call := func(endpoint string) *goMcp.CallToolResult {
		res, err := run(context.Background(), toolRequest(map[string]any{
			"query": "SELECT * {} LIMIT 1", "endpoint": endpoint,
		}))
		if err != nil {
			t.Fatalf("endpoint %q: %v", endpoint, err)
		}
		return res
	}

	for _, ep := range []string{outside.URL, outside.URL + "/x", "http://169.254.169.254/", "file:///etc/passwd"} {
		res := call(ep)
		if !res.IsError {
			t.Errorf("endpoint %q: tool succeeded, want refusal", ep)
		}
		if text := res.Content[0].(goMcp.TextContent).Text; strings.Contains(text, ep) {
			t.Errorf("endpoint %q: refusal echoes the argument: %s", ep, text)
		}
	}
	if n := outsideHits.Load(); n != 0 {
		t.Fatalf("an unconfigured URL received %d request(s)", n)
	}

	for _, ep := range []string{"configured", "Configured", configured.URL, ""} {
		if res := call(ep); res.IsError {
			t.Errorf("endpoint %q: %v", ep, res.Content)
		}
	}
	if n := configuredHits.Load(); n != 4 {
		t.Fatalf("configured endpoint received %d requests, want 4", n)
	}
}
