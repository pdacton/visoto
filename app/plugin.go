package app

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/access"
	"github.com/pdacton/visoto/internal/chat"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/logger"
	"github.com/prometheus/client_golang/prometheus"
)

// The extension points of the server. The open-source build runs without
// plugins; the commercial edition passes its own to Main (UA-9).

// Action is what a route does with the store it addresses; see the constants.
type Action = access.Action

const (
	ActionPublic   = access.Public
	ActionBrowse   = access.Browse
	ActionSPARQL   = access.SPARQL
	ActionUpload   = access.Upload
	ActionAdmin    = access.Admin
	ActionSignedIn = access.SignedIn
	// ActionExternalAI is asked when the chat's tools read a store: refusing
	// it keeps that store's data from reaching outside AI providers (AG-27).
	ActionExternalAI = access.ExternalAI
)

// Access is one authorization decision: an Action on a store, optionally for
// one resource IRI.
type Access = access.Request

// Authorizer decides every guarded request. See access.Authorizer for the
// context contract: context.Background() means an anonymous caller.
type Authorizer = access.Authorizer

// Plugin extends the server. Init runs once, after the configuration, the
// catalogs and the core middlewares are set up and before any core route is
// registered — so middleware a plugin adds applies to every route.
type Plugin interface {
	Init(h *Host) error
}

// Store is a configured SPARQL endpoint as plugins see it. Its URL and
// credentials stay inside the core.
type Store struct {
	Slug    string
	Name    string
	Default bool
}

// Host is what a plugin gets to work with.
type Host struct {
	// ConfigPath is the visoto.config the server loaded; a plugin reads its own
	// section from it.
	ConfigPath string
	// DataDir is the directory for local state (SQLite files).
	DataDir string

	table      *routeTable
	collectors *[]prometheus.Collector
}

// DecodeConfig decodes visoto.config into v, with the core's ${VAR} and .env
// expansion; a plugin declares only its own section, e.g. a struct with an
// `Accounts … toml:"accounts"` field.
func (h *Host) DecodeConfig(v any) error { return config.DecodeFile(h.ConfigPath, v) }

// Logger is the server's structured logger.
func (h *Host) Logger() *slog.Logger { return logger.Get() }

// RegisterCollector adds a Prometheus collector to /metrics.
func (h *Host) RegisterCollector(c prometheus.Collector) { *h.collectors = append(*h.collectors, c) }

// Use adds middleware that runs on every route, before its guard — the place to
// put the caller's identity into the request context.
func (h *Host) Use(mw ...gin.HandlerFunc) { h.table.router.Use(mw...) }

// Handle registers a plugin route with the access it needs, through the same
// table and guard as the core routes.
func (h *Host) Handle(method, path string, action Action, handlers ...gin.HandlerFunc) {
	h.table.handle(method, path, action, handlers...)
}

// SetAuthorizer replaces the allow-all default. An Authorizer that also
// implements Denier answers refused requests itself.
func (h *Host) SetAuthorizer(a Authorizer) { authz = a }

// ChatGate decides who may use which chat model with whose key, and hears
// about token usage (AI models, architecture §6). The default lets everyone
// use every non-premium instance model on the instance key.
type ChatGate = chat.Gate

// ChatModel is what a ChatGate learns about a model.
type ChatModel = chat.ModelInfo

// ChatUsage is one chat step's token usage.
type ChatUsage = chat.Usage

// Refusal reasons a ChatGate returns from Grant.
const (
	ChatReasonSignIn  = chat.ReasonSignIn
	ChatReasonPremium = chat.ReasonPremium
	ChatReasonNoKey   = chat.ReasonNoKey
	ChatReasonQuota   = chat.ReasonQuota
)

// SetChatGate replaces the open default. A gate must never log or return a
// key to the browser.
func (h *Host) SetChatGate(g ChatGate) { chatGate = g }

// chatGate is the plugin's gate, nil in the open-source build.
var chatGate chat.Gate

// AIProvider is a configured AI provider that takes users' own keys.
type AIProvider struct {
	Name    string // the [ai.providers] name; own keys are stored under it
	Adapter string // "anthropic", "openai-responses", "openai" or "gemini"
}

// AIProviders lists the providers users may store their own key for
// (byo = true), sorted by name.
func (h *Host) AIProviders() []AIProvider {
	var out []AIProvider
	for name, p := range cfg.AI.Providers {
		if p.BYO {
			out = append(out, AIProvider{Name: name, Adapter: p.Adapter})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// TestAIKey checks key against the named provider with a free call (listing
// its models): nil when it works. A rejected key is an error whose text
// starts "ai provider: invalid_key".
func (h *Host) TestAIKey(ctx context.Context, provider, key string) error {
	p, ok := cfg.AI.Providers[provider]
	if !ok || !p.BYO {
		return fmt.Errorf("unknown AI provider %q", provider)
	}
	return chat.CheckKey(ctx, p, key)
}

// Stores lists the configured endpoints.
func (h *Host) Stores() []Store {
	out := make([]Store, 0, len(cfg.Application.SparqlEndpoints))
	def := cfg.Application.DefaultEndpoint()
	for _, ep := range cfg.Application.SparqlEndpoints {
		out = append(out, Store{Slug: ep.Slug, Name: ep.Name, Default: def != nil && def.Slug == ep.Slug})
	}
	return out
}

// RenderName maps a logical template name ("pages/account.html") onto the
// variant registered for the request's language, for plugin handlers that
// render one of the core's templates.
func RenderName(c *gin.Context, templateName string) string { return renderName(c, templateName) }

// TestHost is a Host on a bare router, for testing a plugin against the real
// route guard and /_auth/check without the rest of the server. stores become
// the configured endpoints, the first one the default. It replaces the
// package's configuration and authorizer, so tests that use it must not run in
// parallel.
func TestHost(router *gin.Engine, configPath, dataDir string, stores ...Store) *Host {
	app := config.ApplicationConfig{}
	for i, s := range stores {
		app.SparqlEndpoints = append(app.SparqlEndpoints, config.SparqlEndpoint{
			Slug: s.Slug, Name: s.Name, URL: "http://127.0.0.1:1/" + s.Slug, Default: i == 0,
		})
	}
	// The test config's [ai] section, if any, so a plugin sees its AI
	// providers (AIProviders) as in production.
	var file struct {
		AI config.AIConfig `toml:"ai"`
	}
	_ = config.DecodeFile(configPath, &file)
	cfg = &config.Config{Application: app, AI: file.AI}
	authz = access.AllowAll{}
	chatGate = nil
	var collectors []prometheus.Collector
	t := newRouteTable(router)
	t.GET(authCheckPath, access.Public, authCheckHandler(router))
	return &Host{ConfigPath: configPath, DataDir: dataDir, table: t, collectors: &collectors}
}
