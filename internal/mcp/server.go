package mcp

import (
	"context"
	"encoding/base64"
	"net/http"

	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/pdacton/visoto/internal/access"
	"github.com/pdacton/visoto/internal/classstats"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

// serverInstructions is returned to MCP clients in the initialize response and
// primes the connected assistant on how to use the tools and cite Visoto links.
const serverInstructions = `Visoto is a web application for exploring RDF / Linked Data through SPARQL. All tools are read-only.

Getting started: call list_endpoints to see which SPARQL endpoints are configured, then use discover_classes and search_by_label to orient yourself before writing SPARQL queries. Configured RDF prefixes are injected into queries automatically.

Linking: tool results include visoto_link / <variable>_visoto_link URLs pointing at Visoto's interactive visualization page for each resource. When you mention a resource, class, or query result in your answer, cite it as a markdown link using its visoto_link so the user can open it in Visoto.`

// NewServer creates and returns a configured MCP HTTP handler.
// The returned mux handles POST /mcp (MCP streamable HTTP) and GET /health.
// classStats may be nil (no daily class statistics). authz returns the
// authorizer in force — a getter, because a plugin installs its own after the
// server is built; every tool that touches a store asks it (see guarded).
//
// iconPNG, when non-empty, is announced as the server icon (MCP 2025-11-25
// serverInfo.icons) so clients can show it next to the connector.
func NewServer(cfg *config.Config, preprocessor *sparql.Preprocessor, classStats *classstats.Collector, authz func() access.Authorizer, iconPNG []byte) *Server {
	tc := &toolContext{
		preprocessor: preprocessor,
		cfg:          cfg,
		classStats:   classStats,
		authz:        authz,
	}

	mcpServer := server.NewMCPServer(
		"Visoto SPARQL MCP",
		"1.0.0",
		server.WithToolCapabilities(false),
		server.WithInstructions(serverInstructions),
	)
	if len(iconPNG) > 0 {
		server.WithIcons(goMcp.Icon{
			Src:      "data:image/png;base64," + base64.StdEncoding.EncodeToString(iconPNG),
			MIMEType: "image/png",
			Sizes:    []string{"64x64"},
		})(mcpServer)
	}

	// list_endpoints — no parameters
	mcpServer.AddTool(
		goMcp.NewTool("list_endpoints",
			goMcp.WithDescription("List all configured SPARQL triple store endpoints with their names and URLs."),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.handleListEndpoints,
	)

	// list_prefixes — no parameters
	mcpServer.AddTool(
		goMcp.NewTool("list_prefixes",
			goMcp.WithDescription("List all configured RDF prefix declarations (e.g. schema:, rdf:, dct:)."),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.handleListPrefixes,
	)

	// check_endpoint
	mcpServer.AddTool(
		goMcp.NewTool("check_endpoint",
			goMcp.WithDescription("Check if a SPARQL endpoint is reachable by running ASK {}. Returns status and latency."),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleCheckEndpoint),
	)

	// run_sparql_query
	mcpServer.AddTool(
		goMcp.NewTool("run_sparql_query",
			goMcp.WithDescription(
				"Execute a SPARQL SELECT query against a configured endpoint. "+
					"Configured RDF prefixes (rdf:, schema:, dct:, etc.) are injected automatically — no need to declare them. "+
					"Returns results as JSON rows; URI values come with a <variable>_visoto_link URL to Visoto's "+
					"visualization page — cite these as markdown links when presenting results. "+
					"On failure, returns helpful hints.",
			),
			goMcp.WithString("query",
				goMcp.Description("SPARQL SELECT query text. Prefixes are injected automatically."),
				goMcp.Required(),
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithBoolean("resolve_labels",
				goMcp.Description("If true, resolve IRIs to human-readable labels. Slower but more readable. Default: false."),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.SPARQL, tc.handleRunSPARQLQuery),
	)

	// discover_classes
	mcpServer.AddTool(
		goMcp.NewTool("discover_classes",
			goMcp.WithDescription("Discover the most common RDF types/classes in an endpoint, ordered by instance count. "+
				"Provide graph to scope discovery to a single named graph. "+
				"On GraphDB stores, discovery without graph runs once per named graph and adds the counts up."),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithString("graph",
				goMcp.Description("Optional named-graph IRI to scope discovery to a single graph, "+
					"e.g. https://lindas.admin.ch/fch/termdat. Fast even on very large graphs."),
			),
			goMcp.WithNumber("limit",
				goMcp.Description("Maximum number of classes to return. Default: 100."),
				goMcp.DefaultNumber(100),
				goMcp.Min(1),
				goMcp.Max(1000),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleDiscoverClasses),
	)

	// discover_properties
	mcpServer.AddTool(
		goMcp.NewTool("discover_properties",
			goMcp.WithDescription("Discover the most frequently used RDF predicates/properties in an endpoint."),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithNumber("limit",
				goMcp.Description("Maximum number of properties to return. Default: 100."),
				goMcp.DefaultNumber(100),
				goMcp.Min(1),
				goMcp.Max(1000),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleDiscoverProperties),
	)

	// get_resource
	mcpServer.AddTool(
		goMcp.NewTool("get_resource",
			goMcp.WithDescription("Retrieve all RDF triples (predicate–object pairs) for a given resource IRI. "+
				"The result's visoto_link points at Visoto's interactive page for the resource — cite it as a markdown link."),
			goMcp.WithString("iri",
				goMcp.Description("The full IRI of the resource to retrieve, e.g. https://ld.admin.ch/municipality/351."),
				goMcp.Required(),
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleGetResource),
	)

	// search_by_label
	mcpServer.AddTool(
		goMcp.NewTool("search_by_label",
			goMcp.WithDescription(
				"Search for RDF resources by label text using rdfs:label and skos:prefLabel. "+
					"Case-insensitive substring match.",
			),
			goMcp.WithString("text",
				goMcp.Description("Search string to find in resource labels."),
				goMcp.Required(),
			),
			goMcp.WithString("type_filter",
				goMcp.Description("Optional RDF type IRI to filter results, e.g. https://schema.org/Person."),
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithNumber("limit",
				goMcp.Description("Maximum number of results. Default: 50."),
				goMcp.DefaultNumber(50),
				goMcp.Min(1),
				goMcp.Max(500),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleSearchByLabel),
	)

	// count_instances
	mcpServer.AddTool(
		goMcp.NewTool("count_instances",
			goMcp.WithDescription(
				"Count RDF instances per class in the endpoint. "+
					"Provide class_iri to count only instances of that specific class. "+
					"On endpoints with daily class statistics the answer comes from the latest daily snapshot "+
					"(its date is in the hints) instead of a live query; see class_trends for changes over time.",
			),
			goMcp.WithString("class_iri",
				goMcp.Description("Optional RDF class IRI to count instances for, e.g. https://schema.org/Person. "+
					"If omitted, counts instances for all classes."),
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleCountInstances),
	)

	// class_trends
	mcpServer.AddTool(
		goMcp.NewTool("class_trends",
			goMcp.WithDescription(
				"How the number of instances per class changed over time, from Visoto's daily class statistics "+
					"(collected once a day, only for some endpoints — e.g. LINDAS). Without class_iri: the classes "+
					"that appeared, vanished, grew or shrank most over the last `days` days, and the store size then "+
					"and now; a 'drop' marks a class that lost more than 20%. With class_iri: that class's daily counts.",
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithString("class_iri",
				goMcp.Description("Optional class IRI for its daily series."),
			),
			goMcp.WithNumber("days",
				goMcp.Description("How far back to compare or list. Default: 7."),
				goMcp.DefaultNumber(7),
				goMcp.Min(1),
				goMcp.Max(3650),
			),
			goMcp.WithNumber("limit",
				goMcp.Description("Maximum number of changed classes to return. Default: 50."),
				goMcp.DefaultNumber(50),
				goMcp.Min(1),
				goMcp.Max(1000),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleClassTrends),
	)

	// list_named_graphs
	mcpServer.AddTool(
		goMcp.NewTool("list_named_graphs",
			goMcp.WithDescription(
				"List the named graphs in a SPARQL triple store with approximate triple counts per graph. "+
					"Fast on GraphDB-based stores (like LINDAS); falls back to a slower portable scan without "+
					"counts elsewhere (only graphs containing rdf:type triples are found there). "+
					"Use discover_classes with the graph parameter to see what a graph contains.",
			),
			goMcp.WithString("endpoint",
				goMcp.Description("Endpoint slug from list_endpoints (e.g. 'lindas-prod'). Uses the default endpoint if omitted."),
			),
			goMcp.WithNumber("limit",
				goMcp.Description("Maximum number of graphs to return. Default: 500."),
				goMcp.DefaultNumber(500),
				goMcp.Min(1),
				goMcp.Max(5000),
			),
			goMcp.WithReadOnlyHintAnnotation(true),
			goMcp.WithDestructiveHintAnnotation(false),
		),
		tc.guarded(access.Browse, tc.handleListNamedGraphs),
	)

	// Build the streamable HTTP transport (POST /mcp). The context func derives
	// the public base URL from each request so visoto_link fields point at the
	// origin the client actually reached us on (proxy-aware; localhost in dev).
	httpServer := server.NewStreamableHTTPServer(mcpServer,
		server.WithStateLess(true),
		server.WithHTTPContextFunc(func(ctx context.Context, r *http.Request) context.Context {
			return contextWithBaseURL(ctx, BaseURLFromRequest(r, cfg.Application.Port))
		}),
	)

	mux := http.NewServeMux()
	mux.Handle("/mcp", httpServer)
	// The same server for clients that sign in: an edition with accounts
	// answers 401 here without a token, which is what starts an MCP client's
	// OAuth flow; /mcp itself stays anonymous. Without accounts both are equal.
	mux.Handle("/mcp/signin", httpServer)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	return &Server{mux: mux, mcp: mcpServer}
}
