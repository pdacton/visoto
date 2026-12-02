package config

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
)

// AIConfig is the [ai] section: the AI providers the chat can talk to and the
// models it offers (AG-1). Only model ids reach the browser; api_model, URLs
// and keys stay server-side (AG-3).
//
//	[ai.providers.anthropic]
//	adapter = "anthropic"
//	byo     = true
//
//	[[ai.models]]
//	id        = "claude-haiku"
//	provider  = "anthropic"
//	api_model = "claude-haiku-5-5"
//	label     = "Claude Haiku — fast, cheap"
//
// With no [ai] section at all, Load derives today's setup from
// gemini_api_key (see applyLegacy).
type AIConfig struct {
	Providers map[string]AIProvider `toml:"providers"`
	Models    []AIModel             `toml:"models"`
}

// AIProvider is one AI API, addressed by its key in [ai.providers.<name>].
type AIProvider struct {
	// Adapter is the wire format: "anthropic" (Messages API),
	// "openai-responses" (OpenAI's Responses API, for OpenAI's own models),
	// "openai" (OpenAI-compatible Chat Completions: Mistral, Infomaniak,
	// vLLM, …) or "gemini" (Gemini's native API).
	Adapter string `toml:"adapter"`
	// BaseURL is the API root, e.g. https://api.openai.com/v1. Required for
	// "openai"; the other adapters default to their provider's public API.
	BaseURL string `toml:"base_url"`
	// Key is the instance key, used for models marked instance. Usually
	// "${ENV_VAR}". Optional when no instance model uses this provider.
	Key string `toml:"key" json:"-"`
	// BYO lets users store their own key for this provider (commercial
	// edition, UA-50). Ignored by the open-source build.
	BYO bool `toml:"byo"`
}

// AIModel is one model the chat offers.
type AIModel struct {
	ID       string `toml:"id"`        // stable slug, the only identifier the browser sees
	Provider string `toml:"provider"`  // a key of [ai.providers]
	APIModel string `toml:"api_model"` // the provider's model name, e.g. "claude-haiku-5-5"
	Label    string `toml:"label"`     // shown in the picker; may carry a cost/speed hint
	Instance bool   `toml:"instance"`  // the instance key may pay for it
	Premium  bool   `toml:"premium"`   // instance use needs the premium plan (commercial)
	Default  bool   `toml:"default"`   // the instance default; exactly one
	// Tools: whether the model gets the Visoto MCP tools. Absent = true; set
	// false for a model that does not handle tool calls well (AG-29).
	Tools *bool `toml:"tools"`
}

// UsesTools reports whether the model gets the MCP tools.
func (m AIModel) UsesTools() bool { return m.Tools == nil || *m.Tools }

// AI adapters the chat implements.
const (
	AdapterAnthropic = "anthropic"
	AdapterOpenAI    = "openai"
	// AdapterOpenAIResponses is OpenAI's Responses API: tools on reasoning
	// models, which Chat Completions refuses.
	AdapterOpenAIResponses = "openai-responses"
	AdapterGemini          = "gemini"
)

// The models a config without an [ai] section gets — what the chat used
// before models were configurable.
const (
	LegacyGeminiModel = "gemini-3.1-flash-lite-preview" // instance key: gemini_api_key
	LegacyClaudeModel = "claude-opus-5-5"               // the caller's own Anthropic key
)

var aiSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Model returns the configured model with that id, or nil.
func (a *AIConfig) Model(id string) *AIModel {
	for i := range a.Models {
		if a.Models[i].ID == id {
			return &a.Models[i]
		}
	}
	return nil
}

// DefaultModel returns the instance default, or nil when no model is
// configured (the chat is then unavailable).
func (a *AIConfig) DefaultModel() *AIModel {
	for i := range a.Models {
		if a.Models[i].Default {
			return &a.Models[i]
		}
	}
	return nil
}

// ProviderOf returns the provider a model runs on.
func (a *AIConfig) ProviderOf(m *AIModel) (AIProvider, bool) {
	p, ok := a.Providers[m.Provider]
	return p, ok
}

// applyLegacy keeps a config without an [ai] section working as before
// models were configurable: gemini_api_key becomes one Gemini provider and the
// default model, and a caller's own Anthropic key (commercial edition) runs
// Claude Opus.
func (a *AIConfig) applyLegacy(geminiKey string) {
	if len(a.Providers) > 0 || len(a.Models) > 0 {
		return
	}
	a.Providers = map[string]AIProvider{"anthropic": {Adapter: AdapterAnthropic, BYO: true}}
	a.Models = []AIModel{{ID: "claude-opus", Provider: "anthropic", APIModel: LegacyClaudeModel, Label: "Claude Opus"}}
	if geminiKey == "" {
		return
	}
	a.Providers["gemini"] = AIProvider{Adapter: AdapterGemini, Key: geminiKey}
	a.Models = append([]AIModel{{
		ID:       "gemini",
		Provider: "gemini",
		APIModel: LegacyGeminiModel,
		Label:    "Gemini",
		Instance: true,
		Default:  true,
	}}, a.Models...)
}

// validate fails on a model list the chat could not serve (AG-4). It also
// fills defaults: a missing label becomes the id.
func (a *AIConfig) validate() error {
	names := make([]string, 0, len(a.Providers))
	for name := range a.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := a.Providers[name]
		if !aiSlugPattern.MatchString(name) {
			return fmt.Errorf("ai.providers.%s: name must be lowercase letters, digits and dashes", name)
		}
		switch p.Adapter {
		case AdapterAnthropic, AdapterGemini, AdapterOpenAIResponses:
		case AdapterOpenAI:
			if p.BaseURL == "" {
				return fmt.Errorf("ai.providers.%s: adapter \"openai\" needs a base_url", name)
			}
		default:
			return fmt.Errorf("ai.providers.%s: unknown adapter %q (want %q, %q, %q or %q)",
				name, p.Adapter, AdapterAnthropic, AdapterOpenAIResponses, AdapterOpenAI, AdapterGemini)
		}
		if p.BaseURL != "" {
			u, err := url.Parse(p.BaseURL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("ai.providers.%s: base_url %q is not an http(s) URL", name, p.BaseURL)
			}
		}
	}

	seen := map[string]bool{}
	defaults := 0
	for i := range a.Models {
		m := &a.Models[i]
		if !aiSlugPattern.MatchString(m.ID) {
			return fmt.Errorf("ai.models[%d]: id %q must be lowercase letters, digits and dashes", i, m.ID)
		}
		if seen[m.ID] {
			return fmt.Errorf("ai.models: duplicate id %q", m.ID)
		}
		seen[m.ID] = true
		p, ok := a.Providers[m.Provider]
		if !ok {
			return fmt.Errorf("ai.models %q: unknown provider %q", m.ID, m.Provider)
		}
		if m.APIModel == "" {
			return fmt.Errorf("ai.models %q: api_model is empty", m.ID)
		}
		if m.Label == "" {
			m.Label = m.ID
		}
		if m.Instance && p.Key == "" {
			return fmt.Errorf("ai.models %q: instance model, but provider %q has no key", m.ID, m.Provider)
		}
		if !m.Instance && !p.BYO {
			return fmt.Errorf("ai.models %q: can never be used — not instance, and provider %q does not allow own keys (byo)", m.ID, m.Provider)
		}
		if m.Default {
			defaults++
			if !m.Instance || m.Premium {
				return fmt.Errorf("ai.models %q: the default must be an instance model and not premium", m.ID)
			}
		}
	}
	// A default is needed as soon as the instance pays for any model; without
	// instance models the chat only runs on callers' own keys.
	instance := false
	for _, m := range a.Models {
		instance = instance || m.Instance
	}
	if defaults > 1 || (instance && defaults != 1) {
		return fmt.Errorf("ai.models: exactly one model must be default, found %d", defaults)
	}
	return nil
}
