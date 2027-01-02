// load application config file from TOML file into Config struct

package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/pdacton/visoto/internal/logger"
)

// TODO: add validation funtions for config fields (e.g. port range, valid URIs, etc.)
// TODO: add constructor function for Config with default values

// OntologyEntry represents a well-known ontology that can be loaded via the upload modal.
type OntologyEntry struct {
	Name  string `toml:"name"  json:"name"`  // Short display name (e.g. "SKOS")
	URL   string `toml:"url"   json:"url"`   // Canonical ontology URL to fetch
	Graph string `toml:"graph" json:"graph"` // Target named graph URI (e.g. "urn:ontology:w3/skos")
	// Namespace is the vocabulary's namespace IRI, declared as the owl:Ontology
	// when the fetched data has none (e.g. "https://cube.link/"). Optional:
	// without it the upload derives one from the data.
	Namespace string `toml:"namespace" json:"namespace,omitempty"`
}

// Config represents the complete application configuration
type Config struct {
	Application ApplicationConfig `toml:"application"`
	RDF         RDFConfig         `toml:"rdf"`
	Logging     LoggingConfig     `toml:"logging"`
	MCP         MCPConfig         `toml:"mcp"`
	AI          AIConfig          `toml:"ai"`
	Ontologies  []OntologyEntry   `toml:"ontologies"`
}

// MCPConfig holds MCP server settings
type MCPConfig struct {
	Port int `toml:"port"` // default 8070
}

// ApplicationConfig holds application-level settings
type ApplicationConfig struct {
	Port            int              `toml:"port"`
	SparqlEndpoint  string           `toml:"sparqlEndpoint"`  // Default SPARQL endpoint
	SparqlEndpoints []SparqlEndpoint `toml:"sparqlEndpoints"` // Named endpoints for menu
	Timeout         int              `toml:"timeout"`         // timeout in seconds
	GeminiAPIKey    string           `toml:"gemini_api_key"`  // API key for Google Gemini

	// AllowPrivateUploadURLs permits the URL-mode upload (/api/upload) to fetch
	// private, loopback, and link-local addresses. Off by default to prevent
	// SSRF; enable in dev/test configs that fetch from http://localhost.
	AllowPrivateUploadURLs bool `toml:"allow_private_upload_urls"`

	// MaxUploadMB caps one /api/upload body — the uploaded file or the fetched
	// URL — in MiB. Larger uploads are rejected, never truncated. Default 200.
	MaxUploadMB int `toml:"max_upload_mb"`

	// Languages is the closed set of UI languages the site offers, in the order
	// the topbar picker lists them, each with the label shown in that picker. An
	// empty-string code is legal and meaningful: it is the "no language" choice
	// (reserved semantics for RDF literal filtering — untagged literals only),
	// and for UI strings it renders the base catalog. Every non-empty code needs
	// a locales/<code>.toml catalog.
	//
	// Caddy normalizes the request into X-Site-Lang and cannot read this file,
	// so deploy.sh generates its language maps from this list (cmd/caddylang).
	// lang.Set still re-cleans the header against it, so a stale map can only
	// fall back to DefaultLanguage, never inject an unknown code.
	Languages []Language `toml:"languages"`

	// DefaultLanguage is used when the request expresses no usable preference.
	// Must be the code of a member of Languages.
	DefaultLanguage string `toml:"default_language"`

	// MetricsToken guards GET /metrics (Prometheus text format): requests need
	// "Authorization: Bearer <token>". Empty = /metrics answers 404, so the
	// endpoint is never open by accident. json:"-" like the endpoint secrets.
	MetricsToken string `toml:"metrics_token" json:"-"`

	// FeedbackURL is the GitHub "new issue" URL the topbar feedback button hands
	// off to, e.g. https://github.com/pdacton/visoto/issues/new?template=feedback.yml.
	// The browser appends the title and page context as query parameters. Empty
	// (or not https) hides the button.
	FeedbackURL string `toml:"feedback_url"`

	// GraphLayouts configures the server-side shared Graph Explorer layouts
	// (internal/graphlayout).
	GraphLayouts GraphLayoutsConfig `toml:"graph_layouts"`
}

// GraphLayoutsConfig is the [application.graph_layouts] table. Zero values
// fall back to the defaults below, so an absent table means "off".
type GraphLayoutsConfig struct {
	// Mode is "off" (default: shared layouts are served, never written) or
	// "open" (anyone may share a layout and move a page's default).
	Mode        string `toml:"mode"`
	KeepPerPage int    `toml:"keep_per_page"` // snapshots kept per page and graph; default 20
	MaxBytes    int    `toml:"max_bytes"`     // largest accepted request body; default 512 KiB
	MaxRows     int    `toml:"max_rows"`      // total snapshots before writes are refused; default 50000
}

// Writable reports whether layouts may be shared.
func (g GraphLayoutsConfig) Writable() bool { return g.Mode == "open" }

// Keep is KeepPerPage with its default.
func (g GraphLayoutsConfig) Keep() int { return orDefault(g.KeepPerPage, 20) }

// BodyLimit is MaxBytes with its default.
func (g GraphLayoutsConfig) BodyLimit() int { return orDefault(g.MaxBytes, 512*1024) }

// RowLimit is MaxRows with its default.
func (g GraphLayoutsConfig) RowLimit() int { return orDefault(g.MaxRows, 50000) }

func orDefault(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// Language is one entry in the UI language picker.
type Language struct {
	// Code is the value carried by the site-lang cookie and the X-Site-Lang
	// header, and the name of the locales/<code>.toml catalog. "" is the
	// "no language" choice.
	Code string `toml:"code"`
	// Label is what the picker displays. Conventionally the language's own
	// endonym ("Deutsch", not "German"), so the picker reads the same whichever
	// language the page is currently rendered in — which is what a reader
	// looking for their own language needs. It is a literal, not a message key:
	// one label per code, identical in every locale.
	Label string `toml:"label"`

	// Name is the full language name shown in the picker's dropdown menu, while
	// Label stays the compact form shown in the closed topbar control. Optional:
	// when unset it falls back to Label, so a config that only lists labels
	// keeps working unchanged. Like Label it is a literal, not a message key.
	Name string `toml:"name"`
}

// DisplayName is the full name to show in the language menu: Name when the
// config supplies one, otherwise the compact Label.
func (l Language) DisplayName() string {
	if n := strings.TrimSpace(l.Name); n != "" {
		return n
	}
	return l.Label
}

// SparqlEndpoint represents a named SPARQL endpoint configuration
type SparqlEndpoint struct {
	Name string `toml:"name"` // Display name (e.g., "LINDAS", "Wikidata")
	// URL is server-side only, hence json:"-" — the same serialisation path
	// as the credentials below would otherwise put every endpoint's URL,
	// including Docker-private hosts, into the HTML of every page. The wire
	// identifier is Slug.
	URL     string `toml:"url" json:"-"` // Full endpoint URL
	Default bool   `toml:"default"`      // Optional: mark as default
	Monitor bool   `toml:"monitor"`      // Enable health monitoring for this endpoint
	Tag     string `toml:"tag"`          // Logical group tag for UI customization (e.g., "lindas", "stadtzuerich")
	Slug    string `toml:"slug"`         // Unique URL-safe identifier for the ?endpoint= query param (shareable links)
	// Write credentials. json:"-" is load-bearing, not cosmetic: this struct
	// reaches templates as TemplateData.SparqlEndpoints, which is serialised
	// wholesale by the footer's raw-data dump. Without these tags encoding/json exports the field names and
	// these secrets end up in the HTML of every page. They are only ever read
	// server-side (internal/upload, internal/export, internal/sparqlproxy) via
	// ApplyAuth below to set an Authorization header, so nothing needs them on
	// the wire.
	Username       string `toml:"username"     json:"-"` // Optional basic auth username for write operations
	Password       string `toml:"password"     json:"-"` // Optional basic auth password for write operations
	AccessToken    string `toml:"access_token" json:"-"` // Optional Bearer token for write operations (takes precedence over username/password)
	SearchProvider string `toml:"search_provider"`       // FTS provider: "stardog" (default), "graphdb" (Simple FTS), "graphdb-lucene" (auto-discovered Lucene connectors), "fuseki", "qlever", "sparql-query"
	ExportProvider string `toml:"export_provider"`       // optional export provider override: "graphdb", "gsp", "construct"
	// ClassStats enables the daily class-instance count (internal/classstats)
	// for this endpoint. Opt-in: a run sends one query per used class.
	ClassStats bool `toml:"class_stats"`
	// ClassStatsFrom names (by slug) another endpoint whose snapshot this one
	// serves — for a cached twin of the same store, so it is not counted twice.
	ClassStatsFrom string `toml:"class_stats_from"`
	// Prefixes optionally redeclares [rdf] prefixes for this endpoint only, in
	// the same formats. An entry replaces the global prefix of the same name, so
	// e.g. `schema: https://schema.org/` points every schema: term — in template
	// queries, magic properties and template resolution — at the https namespace
	// on an endpoint that uses it, without doubling any query.
	Prefixes []string `toml:"prefixes"`
	// MagicProperties optionally replaces [rdf.magic_properties] entries for this
	// endpoint only, key by key: for a store that rejects or lacks one of the
	// global alternatives.
	MagicProperties map[string]string `toml:"magic_properties"`
	// PropertyTableRows caps the entities a propertyTable loads from this endpoint,
	// for a store that delivers large results slowly. 0 means no cap of its own.
	PropertyTableRows int `toml:"property_table_rows"`
	// ParsedPrefixes is the global prefix list merged with Prefixes (set by Load).
	ParsedPrefixes []Prefix `toml:"-" json:"-"`
}

// ClassStatsSlug is the slug whose class-count snapshot serves this endpoint:
// its own when it collects, the ClassStatsFrom source otherwise, "" for none.
func (e *SparqlEndpoint) ClassStatsSlug() string {
	if e.ClassStats {
		return e.Slug
	}
	return e.ClassStatsFrom
}

// ApplyAuth sets the Authorization header on req from the endpoint's
// credentials. Priority: Bearer access_token > Basic username/password > none.
//
// It lives here, next to the json:"-" fields above, because it is the only
// thing those secrets exist for — internal/export, internal/upload and
// internal/sparqlproxy all funnel through it rather than repeating the switch.
func (e *SparqlEndpoint) ApplyAuth(req *http.Request) {
	switch {
	case e.AccessToken != "":
		req.Header.Set("Authorization", "Bearer "+e.AccessToken)
	case e.Username != "":
		req.SetBasicAuth(e.Username, e.Password)
	}
}

// Writable reports whether visoto may write to the endpoint (upload, delete
// graph). Write credentials are the opt-in: public read-only endpoints have
// none, and writing to them fails late with whatever their proxy answers
// (e.g. nginx's 413 for a large upload). Value receiver so templates can call
// it on the endpoints they range over.
func (e SparqlEndpoint) Writable() bool {
	return e.AccessToken != "" || e.Username != ""
}

// RDFConfig holds RDF-related settings
type RDFConfig struct {
	Prefixes        []string `toml:"prefixes"`
	ParsedPrefixes  []Prefix
	TypePriority    []string          `toml:"type_priority"`    // Priority order for RDF types in template resolution
	MagicProperties map[string]string `toml:"magic_properties"` // visoto:<key> tokens expanded to property paths in queries
}

// Prefix represents a single RDF prefix definition
type Prefix struct {
	Name string // prefix name (e.g., "rdf", "rdfs")
	URI  string // URI enclosed in <> or without
}

// LoggingConfig holds logging configuration
type LoggingConfig struct {
	Level  string `toml:"level"`  // "DEBUG", "INFO", "WARN", "ERROR"
	Format string `toml:"format"` // "json" or "text"
	Output string `toml:"output"` // "stdout", "stderr", or file path
}

// envRefPattern matches a ${VAR} reference. The name is restricted to the
// POSIX environment-variable charset so a TOML value containing a literal
// "${" (a SPARQL snippet, say) cannot be mistaken for a reference.
var envRefPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnvRefs replaces every ${VAR} in the raw config with the value of that
// environment variable.
//
// An unset or empty variable is a hard error, never an empty substitution: the
// only values written this way are credentials, and silently expanding an
// access_token to "" would send an `Authorization: Bearer ` header and fail at
// the endpoint as a confusing 401 rather than here as a clear startup error.
//
// Comments are skipped, so documenting the syntax in visoto.config.example
// ("# access_token = \"${MY_TOKEN}\"") does not demand that MY_TOKEN be set.
// The scan is line-based and ignores the fact that a `#` can appear inside a
// TOML string: treating such a line as a comment only means a ${VAR} to its
// right is left unexpanded, and no real config puts a credential there.
//
// Values are injected verbatim. A secret containing a `"` would produce invalid
// TOML and surface as a parse error on the next line, which is acceptable for
// machine-generated tokens.
// DecodeFile decodes the config file at configPath into v with the same ${VAR}
// and .env expansion Load applies — for an edition that keeps its own section
// (e.g. [accounts]) in visoto.config. Keys v does not declare are ignored.
func DecodeFile(configPath string, v any) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	if err := loadDotEnv(filepath.Join(filepath.Dir(configPath), ".env")); err != nil {
		return fmt.Errorf("failed to read .env: %w", err)
	}
	expanded, err := expandEnvRefs(data)
	if err != nil {
		return fmt.Errorf("failed to resolve env references in %s: %w", configPath, err)
	}
	return toml.Unmarshal(expanded, v)
}

func expandEnvRefs(data []byte) ([]byte, error) {
	var missing []string

	expandLine := func(line []byte) []byte {
		return envRefPattern.ReplaceAllFunc(line, func(match []byte) []byte {
			name := string(envRefPattern.FindSubmatch(match)[1])
			val := os.Getenv(name)
			if val == "" {
				missing = append(missing, name)
				return match
			}
			return []byte(val)
		})
	}

	lines := bytes.Split(data, []byte("\n"))
	for i, line := range lines {
		if idx := bytes.IndexByte(line, '#'); idx >= 0 {
			lines[i] = append(expandLine(line[:idx]), line[idx:]...)
			continue
		}
		lines[i] = expandLine(line)
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("environment variable(s) not set or empty: %s", strings.Join(missing, ", "))
	}
	return bytes.Join(lines, []byte("\n")), nil
}

// loadDotEnv sets variables from a KEY=VALUE .env file so ${VAR} references
// resolve under a plain `go run` — docker compose reads .env itself, but nothing
// else does. A variable already present in the environment is never
// overwritten: the real environment (compose, CI, the shell) wins. A missing
// file is not an error.
//
// Supported: blank lines, `#` comments, an optional `export ` prefix, and
// values wrapped in matching single or double quotes (stripped, no escapes).
func loadDotEnv(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		if _, set := os.LookupEnv(key); set || key == "" {
			continue
		}
		if err := os.Setenv(key, val); err != nil {
			return err
		}
	}
	return nil
}

// Load reads and parses the TOML config file
// Returns loaded config with defaults for missing values
func Load(configPath string) (*Config, error) {
	// Set defaults
	cfg := &Config{
		Application: ApplicationConfig{
			Port:            8080,
			Timeout:         30,
			Languages:       DefaultLanguages(),
			DefaultLanguage: "en",
		},
		Logging: LoggingConfig{
			Level:  "INFO",
			Format: "text",
			Output: "stdout",
		},
		MCP: MCPConfig{
			Port: 8070,
		},
	}

	// Try to read the config file
	data, err := os.ReadFile(configPath)
	if err != nil {
		return cfg, fmt.Errorf("failed to read config file %s: %w", configPath, err)
	}

	// Substitute ${VAR} references before parsing so secrets (endpoint
	// access_token / username / password) can live in the environment instead
	// of in the config file. Done on the raw text rather than per-field so it
	// works for any key without the struct having to opt in. The .env next to
	// the config file is loaded first so a local `go run` sees the same secrets
	// docker compose would inject.
	if err := loadDotEnv(filepath.Join(filepath.Dir(configPath), ".env")); err != nil {
		return cfg, fmt.Errorf("failed to read .env: %w", err)
	}
	expanded, err := expandEnvRefs(data)
	if err != nil {
		return cfg, fmt.Errorf("failed to resolve env references in %s: %w", configPath, err)
	}

	// Parse TOML format
	if err := toml.Unmarshal(expanded, cfg); err != nil {
		return cfg, fmt.Errorf("failed to parse TOML config %s: %w", configPath, err)
	}

	// Parse prefix strings into Prefix structs
	cfg.RDF.ParsedPrefixes = cfg.RDF.ParsePrefixStrings()
	cfg.Application.mergeEndpointPrefixes(cfg.RDF.ParsedPrefixes)

	// The slug is the only endpoint identifier that crosses the wire (URL params,
	// cookie, API params), so every configured endpoint must carry a usable one.
	if err := cfg.Application.validateEndpointSlugs(); err != nil {
		return cfg, fmt.Errorf("invalid endpoint config in %s: %w", configPath, err)
	}
	if err := cfg.Application.validateClassStatsFrom(); err != nil {
		return cfg, fmt.Errorf("invalid endpoint config in %s: %w", configPath, err)
	}

	// The chat's models (AG-1, AG-4): a config without [ai] keeps today's
	// Gemini setup; a broken model list fails startup.
	cfg.AI.applyLegacy(cfg.Application.GeminiAPIKey)
	if err := cfg.AI.validate(); err != nil {
		return cfg, fmt.Errorf("invalid ai config in %s: %w", configPath, err)
	}

	switch cfg.Application.GraphLayouts.Mode {
	case "", "off", "open":
	default:
		return cfg, fmt.Errorf("invalid config in %s: graph_layouts.mode = %q (want \"off\" or \"open\")", configPath, cfg.Application.GraphLayouts.Mode)
	}

	// A config that lists a language with no catalog, or a default outside the
	// list, would silently render half-translated pages — fail fast instead.
	if err := cfg.Application.validateLanguages(); err != nil {
		return cfg, fmt.Errorf("invalid language config in %s: %w", configPath, err)
	}

	// The PORT env var, when set, overrides the port from the config file.
	// This lets a second instance run on a different port without editing
	// visoto.config (e.g. PORT=8061 go run ./cmd/visoto/).
	if portEnv := os.Getenv("PORT"); portEnv != "" {
		port, err := strconv.Atoi(portEnv)
		if err != nil || port < 1 || port > 65535 {
			return cfg, fmt.Errorf("invalid PORT env var %q: must be an integer in 1..65535", portEnv)
		}
		cfg.Application.Port = port
		logger.Get().Info("port overridden by PORT env var", slog.Int("port", port))
	}

	return cfg, nil
}

// GetTimeout returns the timeout as a time.Duration
func (c *Config) GetTimeout() time.Duration {
	return time.Duration(c.Application.Timeout) * time.Second
}

// GetPort returns the formatted port string ":8080" instead of int for router.Run()
func (c *Config) GetPort() string {
	return fmt.Sprintf(":%d", c.Application.Port)
}

// GetNamedEndpointsMap returns SPARQL endpoints as a map[name]url for quick lookup
func (a *ApplicationConfig) GetNamedEndpointsMap() map[string]string {
	m := make(map[string]string)
	for _, ep := range a.SparqlEndpoints {
		m[ep.Name] = ep.URL
	}
	return m
}

// UploadLimit is MaxUploadMB in bytes, with its default.
func (a *ApplicationConfig) UploadLimit() int64 {
	return int64(orDefault(a.MaxUploadMB, 200)) << 20
}

// DefaultEndpoint returns the endpoint marked default = true, else the first
// configured endpoint, or nil when no endpoints are configured (bare
// sparql_endpoint-only configs).
func (a *ApplicationConfig) DefaultEndpoint() *SparqlEndpoint {
	for i := range a.SparqlEndpoints {
		if a.SparqlEndpoints[i].Default {
			return &a.SparqlEndpoints[i]
		}
	}
	if len(a.SparqlEndpoints) > 0 {
		return &a.SparqlEndpoints[0]
	}
	return nil
}

// validateEndpointSlugs requires every configured endpoint to have a non-empty
// slug, unique case-insensitively (GetEndpointBySlug matches with EqualFold).
func (a *ApplicationConfig) validateEndpointSlugs() error {
	seen := make(map[string]string, len(a.SparqlEndpoints))
	for _, ep := range a.SparqlEndpoints {
		if ep.Slug == "" {
			return fmt.Errorf("endpoint %q has no slug; every endpoint needs a unique slug", ep.Name)
		}
		key := strings.ToLower(ep.Slug)
		if other, dup := seen[key]; dup {
			return fmt.Errorf("endpoints %q and %q share slug %q (case-insensitive)", other, ep.Name, ep.Slug)
		}
		seen[key] = ep.Name
	}
	return nil
}

// validateClassStatsFrom requires every class_stats_from to name an endpoint
// that collects (class_stats = true); a chain or a typo would silently leave
// the endpoint without counts.
func (a *ApplicationConfig) validateClassStatsFrom() error {
	for _, ep := range a.SparqlEndpoints {
		if ep.ClassStatsFrom == "" {
			continue
		}
		src := a.GetEndpointBySlug(ep.ClassStatsFrom)
		if src == nil || !src.ClassStats {
			return fmt.Errorf("endpoint %q: class_stats_from = %q must name an endpoint with class_stats = true", ep.Name, ep.ClassStatsFrom)
		}
	}
	return nil
}

// DefaultLanguages is the language set used when visoto.config declares none:
// the four Swiss national languages plus English, and the empty "no language"
// choice. Labels are compact codes, names their endonyms. Returns a fresh
// slice so callers can't mutate it.
func DefaultLanguages() []Language {
	return []Language{
		{Code: "de", Label: "DE", Name: "Deutsch"},
		{Code: "fr", Label: "FR", Name: "Français"},
		{Code: "it", Label: "IT", Name: "Italiano"},
		{Code: "en", Label: "EN", Name: "English"},
		{Code: "rm", Label: "RM", Name: "Rumantsch"},
		{Code: "", Label: "None", Name: "No language"},
	}
}

// LanguageCodes returns just the configured codes, in configured order — the
// form the language resolver and the catalog loader want.
func (a *ApplicationConfig) LanguageCodes() []string {
	codes := make([]string, 0, len(a.Languages))
	for _, l := range a.Languages {
		codes = append(codes, l.Code)
	}
	return codes
}

// validateLanguages checks the structural rules for the UI language set: at
// least one entry, no duplicate codes, well-formed non-empty codes, a label on
// every entry, and a default that is a member of the list. An empty
// `languages` in the file falls back to DefaultLanguages rather than leaving the
// site with no languages at all.
//
// Whether each code actually has a translation catalog is checked by
// internal/i18n at bundle load — this package deliberately knows nothing about
// locale files.
func (a *ApplicationConfig) validateLanguages() error {
	if len(a.Languages) == 0 {
		a.Languages = DefaultLanguages()
	}
	seen := make(map[string]bool, len(a.Languages))
	for _, l := range a.Languages {
		if l.Code != strings.ToLower(strings.TrimSpace(l.Code)) {
			return fmt.Errorf("language code %q must be lowercase and unpadded", l.Code)
		}
		if l.Code != "" && !languageCodeRe.MatchString(l.Code) {
			return fmt.Errorf("language %q is not a bare language code (e.g. \"de\", \"rm\")", l.Code)
		}
		if seen[l.Code] {
			return fmt.Errorf("language %q is listed twice", l.Code)
		}
		// Without a label the picker would render a blank, unselectable-looking
		// option — worse than refusing to start.
		if strings.TrimSpace(l.Label) == "" {
			return fmt.Errorf("language %q has no label", l.Code)
		}
		seen[l.Code] = true
	}
	// No empty-string special case here: Load seeds DefaultLanguage to "en", so a
	// literal "" reaching this point was written deliberately, and "" is a legal
	// member of the set.
	if !seen[a.DefaultLanguage] {
		return fmt.Errorf("default_language %q is not among the configured languages %v",
			a.DefaultLanguage, a.LanguageCodes())
	}
	return nil
}

// languageCodeRe matches a bare ISO 639 code. Region subtags are deliberately
// rejected: X-Site-Lang values are normalized to base codes, and a configured
// "de-CH" would never be matched by lang.Set.Clean.
var languageCodeRe = regexp.MustCompile(`^[a-z]{2,3}$`)

// GetEndpointByURL returns the SparqlEndpoint with the given URL, or nil if
// no configured endpoint uses that URL.
func (a *ApplicationConfig) GetEndpointByURL(url string) *SparqlEndpoint {
	for i := range a.SparqlEndpoints {
		if a.SparqlEndpoints[i].URL == url {
			return &a.SparqlEndpoints[i]
		}
	}
	return nil
}

// mergeEndpointPrefixes sets each endpoint's ParsedPrefixes: the global list
// with the endpoint's own entries replacing same-named ones in place and new
// names appended. Endpoints without overrides share the global slice.
func (a *ApplicationConfig) mergeEndpointPrefixes(global []Prefix) {
	for i := range a.SparqlEndpoints {
		ep := &a.SparqlEndpoints[i]
		overrides := parsePrefixLines(ep.Prefixes)
		if len(overrides) == 0 {
			ep.ParsedPrefixes = global
			continue
		}
		merged := append([]Prefix(nil), global...)
		for _, o := range overrides {
			replaced := false
			for j := range merged {
				if merged[j].Name == o.Name {
					merged[j] = o
					replaced = true
					break
				}
			}
			if !replaced {
				merged = append(merged, o)
			}
		}
		ep.ParsedPrefixes = merged
	}
}

// EndpointPrefixesMap returns each endpoint's merged prefixes keyed by URL, for
// sparql.QueryInput.EndpointPrefixes.
func (a *ApplicationConfig) EndpointPrefixesMap() map[string][]Prefix {
	m := make(map[string][]Prefix, len(a.SparqlEndpoints))
	for _, ep := range a.SparqlEndpoints {
		m[ep.URL] = ep.ParsedPrefixes
	}
	return m
}

// EndpointMagicProperties returns, keyed by URL, the merged magic properties of
// each endpoint that overrides any, for sparql.QueryInput.EndpointMagicProperties.
func (c *Config) EndpointMagicProperties() map[string]map[string]string {
	m := make(map[string]map[string]string)
	for _, ep := range c.Application.SparqlEndpoints {
		if len(ep.MagicProperties) > 0 {
			merged := make(map[string]string, len(c.RDF.MagicProperties))
			maps.Copy(merged, c.RDF.MagicProperties)
			maps.Copy(merged, ep.MagicProperties)
			m[ep.URL] = merged
		}
	}
	return m
}

// MagicPropertiesFor returns the magic properties in effect for an endpoint URL.
func (c *Config) MagicPropertiesFor(endpointURL string) map[string]string {
	if merged, ok := c.EndpointMagicProperties()[endpointURL]; ok {
		return merged
	}
	return c.RDF.MagicProperties
}

// ExpandCURIE expands "name:local" against prefixes. Anything that is not a
// CURIE with a declared prefix name, including a full IRI, is returned unchanged.
func ExpandCURIE(s string, prefixes []Prefix) string {
	name, local, ok := strings.Cut(s, ":")
	if !ok || strings.HasPrefix(local, "//") {
		return s
	}
	for _, p := range prefixes {
		if p.Name == name {
			return strings.Trim(p.URI, "<>") + local
		}
	}
	return s
}

// PrefixesFor returns the prefixes in effect for the endpoint at endpointURL:
// its merged list, or the global [rdf] prefixes for an unconfigured URL.
func (c *Config) PrefixesFor(endpointURL string) []Prefix {
	if ep := c.Application.GetEndpointByURL(endpointURL); ep != nil && ep.ParsedPrefixes != nil {
		return ep.ParsedPrefixes
	}
	return c.RDF.ParsedPrefixes
}

// GetEndpointBySlug returns the SparqlEndpoint with the given slug (case-insensitive),
// or nil if no endpoint has that slug configured. Endpoints with an empty Slug never match.
func (a *ApplicationConfig) GetEndpointBySlug(slug string) *SparqlEndpoint {
	for i := range a.SparqlEndpoints {
		if a.SparqlEndpoints[i].Slug != "" && strings.EqualFold(a.SparqlEndpoints[i].Slug, slug) {
			return &a.SparqlEndpoints[i]
		}
	}
	return nil
}

// ParsePrefixStrings parses an array of prefix strings into Prefix structs
// Supports both SPARQL notation (PREFIX rdf: <uri>) and Turtle notation (@prefix rdf: <uri> .)
// Also supports short notation (key: uri)
func (r *RDFConfig) ParsePrefixStrings() []Prefix {
	return parsePrefixLines(r.Prefixes)
}

// parsePrefixLines parses prefix declarations in any of the formats accepted
// by ParsePrefixStrings.
func parsePrefixLines(lines []string) []Prefix {
	var prefixes []Prefix

	// Regex patterns for different prefix formats (case-insensitive for PREFIX)
	// SPARQL allows optional colon after prefix name
	sparqlPattern := regexp.MustCompile(`(?i)^\s*PREFIX\s+(\w+)\s*:?\s*<([^>]+)>\s*$`)
	turtlePattern := regexp.MustCompile(`^\s*@prefix\s+(\w+)\s*:\s*<([^>]+)>\s*\.\s*$`)
	shortPattern := regexp.MustCompile(`^\s*(\w+)\s*:\s*(.+?)\s*$`)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Try SPARQL format first
		if matches := sparqlPattern.FindStringSubmatch(line); matches != nil {
			prefixes = append(prefixes, Prefix{
				Name: matches[1],
				URI:  "<" + matches[2] + ">",
			})
			continue
		}

		// Try Turtle format
		if matches := turtlePattern.FindStringSubmatch(line); matches != nil {
			prefixes = append(prefixes, Prefix{
				Name: matches[1],
				URI:  "<" + matches[2] + ">",
			})
			continue
		}

		// Try short format (key: uri)
		if matches := shortPattern.FindStringSubmatch(line); matches != nil {
			uri := strings.TrimSpace(matches[2])
			// Add angle brackets if not present
			if !strings.HasPrefix(uri, "<") {
				uri = "<" + uri + ">"
			}
			prefixes = append(prefixes, Prefix{
				Name: matches[1],
				URI:  uri,
			})
			continue
		}

		// Warn about unmatched prefix line
		log := logger.Get()
		log.Warn("invalid prefix format",
			slog.String("prefix", line),
			slog.String("expected_format", "PREFIX name: <uri>"))
	}

	return prefixes
}
