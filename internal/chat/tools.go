package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	mcpClient "github.com/mark3labs/mcp-go/client"
	mcpTransport "github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	mcpCallTimeout       = 60 * time.Second
	maxAgenticIterations = 5
)

// toolDecl is one MCP tool as every adapter gets it: a name, a description
// and a JSON Schema for the arguments.
type toolDecl struct {
	name        string
	description string
	schema      map[string]any
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

// toolDecls lists the Visoto MCP tools the chat offers. Hand-copied from the
// MCP server for now; read from it via ListTools once the chat calls it
// in-process (roadmap 1.4).
func toolDecls() []toolDecl {
	endpoint := prop("string", "Endpoint name or URL. Uses the default endpoint if omitted.")
	return []toolDecl{
		{"list_endpoints", "List all configured SPARQL triple store endpoints with their names and URLs.", obj(map[string]any{})},
		{"list_prefixes", "List all configured RDF prefix declarations (e.g. schema:, rdf:, dct:).", obj(map[string]any{})},
		{"check_endpoint", "Check if a SPARQL endpoint is reachable by running ASK {}. Returns status and latency.",
			obj(map[string]any{"endpoint": prop("string", "Endpoint name (e.g. 'LINDAS prod') or full URL. Uses the default endpoint if omitted.")})},
		{"run_sparql_query", "Execute a SPARQL SELECT query against a configured endpoint. " +
			"Configured RDF prefixes (rdf:, schema:, dct:, etc.) are injected automatically — no need to declare them. " +
			"Returns results as JSON rows. On failure, returns helpful hints.",
			obj(map[string]any{
				"query":          prop("string", "SPARQL SELECT query text. Prefixes are injected automatically."),
				"endpoint":       endpoint,
				"resolve_labels": prop("boolean", "If true, resolve IRIs to human-readable labels. Default: false."),
			}, "query")},
		{"discover_classes", "Discover the most common RDF types/classes in an endpoint, ordered by instance count.",
			obj(map[string]any{"endpoint": endpoint, "limit": prop("number", "Maximum number of classes to return. Default: 100.")})},
		{"discover_properties", "Discover the most frequently used RDF predicates/properties in an endpoint.",
			obj(map[string]any{"endpoint": endpoint, "limit": prop("number", "Maximum number of properties to return. Default: 100.")})},
		{"get_resource", "Retrieve all RDF triples (predicate–object pairs) for a given resource IRI.",
			obj(map[string]any{"iri": prop("string", "The full IRI of the resource to retrieve."), "endpoint": endpoint}, "iri")},
		{"search_by_label", "Search for RDF resources by label text using rdfs:label and skos:prefLabel. Case-insensitive substring match.",
			obj(map[string]any{
				"text":        prop("string", "Search string to find in resource labels."),
				"type_filter": prop("string", "Optional RDF type IRI to filter results, e.g. https://schema.org/Person."),
				"endpoint":    endpoint,
				"limit":       prop("number", "Maximum number of results. Default: 50."),
			}, "text")},
		{"count_instances", "Count RDF instances per class in the endpoint. Provide class_iri to count only instances of a specific class.",
			obj(map[string]any{
				"class_iri": prop("string", "Optional RDF class IRI to count instances for. If omitted, counts for all classes."),
				"endpoint":  endpoint,
			})},
	}
}

// mcpRunner calls tools on the Visoto MCP server at mcpURL. A failure comes
// back as an error result the model sees, never as a Go error.
func mcpRunner(mcpURL string) toolRunner {
	return func(ctx context.Context, name string, args map[string]any) (string, bool) {
		trans, err := mcpTransport.NewStreamableHTTP(mcpURL)
		if err != nil {
			return fmt.Sprintf("MCP transport error: %v", err), true
		}
		client := mcpClient.NewClient(trans)
		callCtx, cancel := context.WithTimeout(ctx, mcpCallTimeout)
		defer cancel()
		if _, err := client.Initialize(callCtx, mcp.InitializeRequest{
			Params: mcp.InitializeParams{ClientInfo: mcp.Implementation{Name: "visoto-chat", Version: "1.0"}},
		}); err != nil {
			return fmt.Sprintf("MCP init failed: %v", err), true
		}
		result, err := client.CallTool(callCtx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}})
		if err != nil {
			return fmt.Sprintf("MCP tool call failed: %v", err), true
		}
		var sb strings.Builder
		for _, c := range result.Content {
			if text, ok := c.(mcp.TextContent); ok {
				sb.WriteString(text.Text)
			}
		}
		if sb.Len() == 0 {
			return "(no result)", result.IsError
		}
		return sb.String(), result.IsError
	}
}
