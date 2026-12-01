package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/access"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

type callerKey struct{}

// chatAuthz admits the "secret" store only to the caller "alice", and
// refuses ExternalAI on the "noai" store (AG-25, AG-27).
type chatAuthz struct{}

func (chatAuthz) Authorize(ctx context.Context, r access.Request) bool {
	switch {
	case r.Action == access.ExternalAI:
		return r.Store != "noai"
	case r.Store == "secret":
		return ctx.Value(callerKey{}) == "alice"
	}
	return true
}

func chatServer() *Server {
	cfg := &config.Config{Application: config.ApplicationConfig{
		SparqlEndpoint: "http://127.0.0.1:1/public",
		SparqlEndpoints: []config.SparqlEndpoint{
			{Name: "Public", Slug: "public", URL: "http://127.0.0.1:1/public", Default: true},
			{Name: "Secret", Slug: "secret", URL: "http://127.0.0.1:1/secret"},
			{Name: "NoAI", Slug: "noai", URL: "http://127.0.0.1:1/noai"},
		},
	}}
	return NewServer(cfg, sparql.New(sparql.QueryInput{EndpointURL: cfg.Application.SparqlEndpoint}), nil,
		func() access.Authorizer { return chatAuthz{} }, nil)
}

func TestChatToolsListsTheServersTools(t *testing.T) {
	tools, err := chatServer().ChatTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"run_sparql_query", "get_resource", "search_by_label", "list_named_graphs"} {
		if !names[want] {
			t.Errorf("tool %s missing from %v", want, names)
		}
	}
}

// The chat's tool calls run with the caller's context: the store a caller may
// browse is open to the chat for them, not for anyone else; a store marked
// "no external AI" is closed to the chat for everyone.
func TestChatCallUsesTheCallersRights(t *testing.T) {
	s := chatServer()
	args := func(ep string) map[string]any {
		return map[string]any{"iri": "https://example.org/x", "endpoint": ep}
	}
	alice := context.WithValue(context.Background(), callerKey{}, "alice")

	if out, isErr := s.ChatCall(context.Background(), "get_resource", args("secret")); !isErr || !strings.Contains(out, "not allowed") {
		t.Errorf("anonymous on secret: %v %q", isErr, out)
	}
	if out, _ := s.ChatCall(alice, "get_resource", args("secret")); strings.Contains(out, "not allowed") {
		t.Errorf("alice on secret was refused: %q", out)
	}
	if out, isErr := s.ChatCall(alice, "get_resource", args("noai")); !isErr || !strings.Contains(out, "external AI") {
		t.Errorf("noai store reached the chat: %v %q", isErr, out)
	}
}

func TestChatLinksAreRelative(t *testing.T) {
	tc := &toolContext{cfg: &config.Config{Application: config.ApplicationConfig{
		Port:            8060,
		SparqlEndpoints: []config.SparqlEndpoint{{Slug: "lindas", URL: "https://lindas.example/query"}},
	}}}
	chat := access.WithExternalAI(contextWithBaseURL(context.Background(), ""))
	if got := tc.visotoLink(chat, "https://example.org/x", "https://lindas.example/query"); !strings.HasPrefix(got, "/resource?iri=") || !strings.HasSuffix(got, "&endpoint=lindas") {
		t.Errorf("chat link = %q, want a relative /resource link", got)
	}
	if got := tc.visotoLink(context.Background(), "https://example.org/x", ""); !strings.HasPrefix(got, "http://localhost:8060/resource") {
		t.Errorf("link without a base = %q", got)
	}
}
