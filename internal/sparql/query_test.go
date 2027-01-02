package sparql

import (
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

func TestExtractDeclaredPrefixes(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  map[string]bool
	}{
		{
			name:  "query with PREFIX",
			query: "PREFIX rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>\nSELECT * WHERE { ?s ?p ?o }",
			want:  map[string]bool{"rdf": true},
		},
		{
			name:  "query with lowercase prefix keyword",
			query: "prefix rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>\nSELECT * WHERE { ?s ?p ?o }",
			want:  map[string]bool{"rdf": true},
		},
		{
			name:  "query with multiple prefixes",
			query: "PREFIX rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>\nPREFIX schema: <http://schema.org/>\nSELECT * WHERE { ?s ?p ?o }",
			want:  map[string]bool{"rdf": true, "schema": true},
		},
		{
			name:  "query without PREFIX",
			query: "SELECT * WHERE { ?s rdf:type schema:Person }",
			want:  map[string]bool{},
		},
		{
			name:  "empty query",
			query: "",
			want:  map[string]bool{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractDeclaredPrefixes(tt.query)
			if len(got) != len(tt.want) {
				t.Errorf("extractDeclaredPrefixes() returned %d prefixes, want %d", len(got), len(tt.want))
			}
			for prefix := range tt.want {
				if !got[prefix] {
					t.Errorf("extractDeclaredPrefixes() missing prefix %q", prefix)
				}
			}
		})
	}
}

func TestExtractUsedPrefixes(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  map[string]bool
	}{
		{
			name:  "query with single prefix usage",
			query: "SELECT * WHERE { ?s rdf:type ?o }",
			want:  map[string]bool{"rdf": true},
		},
		{
			name:  "query with multiple prefix usages",
			query: "SELECT * WHERE { ?s rdf:type schema:Person . ?s skos:prefLabel ?label }",
			want:  map[string]bool{"rdf": true, "schema": true, "skos": true},
		},
		{
			name:  "query with URL (should exclude http/https)",
			query: "SELECT * WHERE { ?s ?p <http://example.com/resource> }",
			want:  map[string]bool{},
		},
		{
			name:  "query with both prefixes and URLs",
			query: "SELECT * WHERE { ?s rdf:type <https://example.com/Person> }",
			want:  map[string]bool{"rdf": true},
		},
		{
			name:  "empty query",
			query: "",
			want:  map[string]bool{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractUsedPrefixes(tt.query)
			if len(got) != len(tt.want) {
				t.Errorf("extractUsedPrefixes() returned %d prefixes, want %d. Got: %v", len(got), len(tt.want), got)
			}
			for prefix := range tt.want {
				if !got[prefix] {
					t.Errorf("extractUsedPrefixes() missing prefix %q", prefix)
				}
			}
		})
	}
}

func TestBuildNeededPrefixBlock(t *testing.T) {
	prefixes := []config.Prefix{
		{Name: "rdf", URI: "http://www.w3.org/1999/02/22-rdf-syntax-ns#"},
		{Name: "rdfs", URI: "http://www.w3.org/2000/01/rdf-schema#"},
		{Name: "schema", URI: "http://schema.org/"},
		{Name: "skos", URI: "http://www.w3.org/2004/02/skos/core#"},
	}

	tests := []struct {
		name        string
		usedSet     map[string]bool
		declaredSet map[string]bool
		wantContain []string
		wantOmit    []string
	}{
		{
			name:        "all prefixes used, none declared",
			usedSet:     map[string]bool{"rdf": true, "schema": true},
			declaredSet: map[string]bool{},
			wantContain: []string{"PREFIX rdf:", "PREFIX schema:"},
			wantOmit:    []string{"PREFIX rdfs:", "PREFIX skos:"},
		},
		{
			name:        "some prefixes already declared",
			usedSet:     map[string]bool{"rdf": true, "schema": true},
			declaredSet: map[string]bool{"rdf": true},
			wantContain: []string{"PREFIX schema:"},
			wantOmit:    []string{"PREFIX rdf:", "PREFIX rdfs:", "PREFIX skos:"},
		},
		{
			name:        "all prefixes declared",
			usedSet:     map[string]bool{"rdf": true, "schema": true},
			declaredSet: map[string]bool{"rdf": true, "schema": true},
			wantContain: []string{},
			wantOmit:    []string{"PREFIX rdf:", "PREFIX schema:"},
		},
		{
			name:        "no prefixes used",
			usedSet:     map[string]bool{},
			declaredSet: map[string]bool{},
			wantContain: []string{},
			wantOmit:    []string{"PREFIX rdf:", "PREFIX schema:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildNeededPrefixBlock(prefixes, tt.usedSet, tt.declaredSet)
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("buildNeededPrefixBlock() should contain %q, got:\n%s", want, got)
				}
			}
			for _, omit := range tt.wantOmit {
				if strings.Contains(got, omit) {
					t.Errorf("buildNeededPrefixBlock() should not contain %q, got:\n%s", omit, got)
				}
			}
		})
	}
}

func TestFinalizeQuery(t *testing.T) {
	prefixes := []config.Prefix{
		{Name: "rdf", URI: "http://www.w3.org/1999/02/22-rdf-syntax-ns#"},
		{Name: "schema", URI: "http://schema.org/"},
		{Name: "schch", URI: "https://schema.ld.admin.ch/"},
	}

	preproc := New(QueryInput{
		EndpointURL: "http://example.com/sparql",
		Prefixes:    prefixes,
	})

	tests := []struct {
		name        string
		query       string
		wantContain []string
		wantOmit    []string
	}{
		{
			name:        "query without prefixes should get needed prefixes added",
			query:       "SELECT * WHERE { ?s rdf:type schema:Person }",
			wantContain: []string{"PREFIX rdf:", "PREFIX schema:", "SELECT * WHERE"},
			wantOmit:    []string{"PREFIX schch:"},
		},
		{
			name:        "query with schch prefix usage",
			query:       "SELECT * WHERE { ?s a schch:TerminologyCollection }",
			wantContain: []string{"PREFIX schch:", "SELECT * WHERE"},
			wantOmit:    []string{"PREFIX rdf:", "PREFIX schema:"},
		},
		{
			name:        "query with existing prefix should not duplicate",
			query:       "PREFIX rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>\nSELECT * WHERE { ?s rdf:type schema:Person }",
			wantContain: []string{"PREFIX schema:", "PREFIX rdf:", "SELECT * WHERE"},
			wantOmit:    []string{"PREFIX schch:"},
		},
		{
			name:        "query with all needed prefixes declared",
			query:       "PREFIX rdf: <http://www.w3.org/1999/02/22-rdf-syntax-ns#>\nPREFIX schema: <http://schema.org/>\nSELECT * WHERE { ?s rdf:type schema:Person }",
			wantContain: []string{"PREFIX rdf:", "PREFIX schema:", "SELECT * WHERE"},
			wantOmit:    []string{"PREFIX schch:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preproc.finalizeQuery(tt.query, "", "")
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("finalizeQuery() should contain %q, got:\n%s", want, got)
				}
			}
			for _, omit := range tt.wantOmit {
				// Count occurrences - if prefix was in original query, that's OK
				// We just don't want it added if it wasn't there
				originalCount := strings.Count(tt.query, omit)
				finalCount := strings.Count(got, omit)
				if finalCount > originalCount {
					t.Errorf("finalizeQuery() should not add %q, got:\n%s", omit, got)
				}
			}
		})
	}
}

// The /api tier passes a bare language code where this parameter used to get a
// full Accept-Language header. Both forms must resolve visoto:dispLang the same
// way, and the empty code must keep its documented "en" neutral.
func TestFinalizeQueryDispLangAcceptsBareCode(t *testing.T) {
	preproc := New(QueryInput{EndpointURL: "http://example.com/sparql"})
	const query = `SELECT ?d WHERE { ?s rdfs:label ?d . FILTER (lang(?d) = visoto:dispLang) }`

	tests := []struct {
		name string
		lang string
		want string
	}{
		{"bare code (the /api tier)", "de", `"de"`},
		{"full header (the page tier)", "de-CH,de;q=0.9,en;q=0.8", `"de"`},
		{"region-tagged bare code", "de-CH", `"de"`},
		// "" is the no-language choice; it resolves to the neutral "en" rather
		// than the configured default, which internal/sparql cannot see.
		{"empty code is the en neutral", "", `"en"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preproc.finalizeQuery(query, tt.lang, "")
			if !strings.Contains(got, "lang(?d) = "+tt.want) {
				t.Errorf("finalizeQuery(%q) should resolve dispLang to %s, got:\n%s", tt.lang, tt.want, got)
			}
			if strings.Contains(got, "visoto:dispLang") {
				t.Errorf("finalizeQuery(%q) left visoto:dispLang unresolved:\n%s", tt.lang, got)
			}
		})
	}
}

func TestFinalizeQueryMagicProperties(t *testing.T) {
	prefixes := []config.Prefix{
		{Name: "rdfs", URI: "http://www.w3.org/2000/01/rdf-schema#"},
		{Name: "schema", URI: "http://schema.org/"},
		{Name: "dct", URI: "http://purl.org/dc/terms/"},
		{Name: "dc", URI: "http://purl.org/dc/elements/1.1/"},
	}

	preproc := New(QueryInput{
		EndpointURL: "http://example.com/sparql",
		Prefixes:    prefixes,
		MagicProperties: map[string]string{
			"description": "rdfs:comment|schema:description|dct:description|dc:description",
			"desc":        "rdfs:comment",
			"dispLang":    "should-never-be-used",
		},
	})

	tests := []struct {
		name        string
		query       string
		wantContain []string
		wantOmit    []string
	}{
		{
			name:        "token expands parenthesized and its prefixes get declared",
			query:       "SELECT ?d WHERE { ?s visoto:description ?d }",
			wantContain: []string{"(rdfs:comment|schema:description|dct:description|dc:description)", "PREFIX rdfs:", "PREFIX schema:", "PREFIX dct:", "PREFIX dc:"},
			wantOmit:    []string{"visoto:description"},
		},
		{
			name:        "word boundary: description is not partially matched by desc",
			query:       "SELECT ?d WHERE { ?s visoto:desc ?d }",
			wantContain: []string{"(rdfs:comment)"},
			wantOmit:    []string{"(rdfs:comment)ription", "visoto:desc"},
		},
		{
			name:        "token usable inside a longer property path",
			query:       "SELECT ?d WHERE { ?s visoto:description/rdfs:label ?d }",
			wantContain: []string{"(rdfs:comment|schema:description|dct:description|dc:description)/rdfs:label"},
		},
		{
			name:        "dispLang stays the built-in language substitution",
			query:       `SELECT ?d WHERE { ?s rdfs:label ?d . FILTER (lang(?d) = visoto:dispLang) }`,
			wantContain: []string{`lang(?d) = "en"`},
			wantOmit:    []string{"should-never-be-used"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preproc.finalizeQuery(tt.query, "", "")
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("finalizeQuery() should contain %q, got:\n%s", want, got)
				}
			}
			for _, omit := range tt.wantOmit {
				if strings.Contains(got, omit) {
					t.Errorf("finalizeQuery() should not contain %q, got:\n%s", omit, got)
				}
			}
		})
	}
}

func TestFinalizeQueryNoMagicProperties(t *testing.T) {
	preproc := New(QueryInput{EndpointURL: "http://example.com/sparql"})
	query := "SELECT ?d WHERE { ?s visoto:description ?d }"
	got := preproc.finalizeQuery(query, "", "")
	if !strings.Contains(got, "visoto:description") {
		t.Errorf("with no magic properties configured the token should pass through, got:\n%s", got)
	}
}

// TestFinalizeQueryEndpointPrefixes checks that the PREFIX block follows the
// endpoint the query is sent to, including prefixes used inside a magic
// property expansion.
func TestFinalizeQueryEndpointPrefixes(t *testing.T) {
	global := []config.Prefix{{Name: "schema", URI: "<http://schema.org/>"}}
	override := []config.Prefix{{Name: "schema", URI: "<https://schema.org/>"}}
	preproc := New(QueryInput{
		EndpointURL:      "https://default.example/sparql",
		Prefixes:         global,
		MagicProperties:  map[string]string{"description": "schema:description"},
		EndpointPrefixes: map[string][]config.Prefix{"https://zh.example/sparql": override},
	})
	query := "SELECT * WHERE { ?s a schema:DefinedTerm ; visoto:description ?d }"

	tests := []struct {
		endpoint string
		want     string
	}{
		{"https://zh.example/sparql", "PREFIX schema: <https://schema.org/>"},
		{"https://default.example/sparql", "PREFIX schema: <http://schema.org/>"},
		{"https://unknown.example/sparql", "PREFIX schema: <http://schema.org/>"},
	}
	for _, tt := range tests {
		got := preproc.finalizeQuery(query, "", tt.endpoint)
		if !strings.Contains(got, tt.want) {
			t.Errorf("finalizeQuery(endpoint %s) should contain %q, got:\n%s", tt.endpoint, tt.want, got)
		}
		if !strings.Contains(got, "(schema:description)") {
			t.Errorf("magic property not expanded:\n%s", got)
		}
	}
}

// TestResolveEndpointRefusesUnconfiguredURLs keeps the query layer from
// sending a request to any URL that is not a configured endpoint (SSRF).
func TestResolveEndpointRefusesUnconfiguredURLs(t *testing.T) {
	p := New(QueryInput{
		EndpointURL:    "https://default.example/sparql",
		NamedEndpoints: map[string]string{"Other": "https://other.example/sparql"},
	})
	for in, want := range map[string]string{
		"":                               "https://default.example/sparql",
		"Other":                          "https://other.example/sparql",
		"https://other.example/sparql":   "https://other.example/sparql",
		"https://default.example/sparql": "https://default.example/sparql",
	} {
		if got, ok := p.resolveEndpoint(in); !ok || got != want {
			t.Errorf("resolveEndpoint(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"http://127.0.0.1:7001/", "https://evil.example/sparql", "other"} {
		if got, ok := p.resolveEndpoint(in); ok {
			t.Errorf("resolveEndpoint(%q) = %q, want refusal", in, got)
		}
	}
	if _, err := p.ExecuteQuery("ASK {}", false, "", "http://127.0.0.1:1/"); err != errEndpointNotConfigured {
		t.Errorf("ExecuteQuery on an unconfigured URL: err = %v, want errEndpointNotConfigured", err)
	}
}
