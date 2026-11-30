package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loadAI writes a config with the given extra TOML and loads it.
func loadAI(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "visoto.config")
	content := "[application]\nport = 8080\nsparqlEndpoint = \"https://example.com/sparql\"\n" + extra
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

const aiValid = `
[ai.providers.gemini]
adapter = "gemini"
key     = "g-key"

[ai.providers.anthropic]
adapter = "anthropic"
byo     = true

[ai.providers.openai]
adapter  = "openai"
base_url = "https://api.openai.com/v1"
byo      = true

[[ai.models]]
id        = "gemini-flash"
provider  = "gemini"
api_model = "gemini-3.1-flash-lite-preview"
label     = "Gemini Flash"
instance  = true
default   = true

[[ai.models]]
id        = "claude-haiku"
provider  = "anthropic"
api_model = "claude-haiku-5-5"

[[ai.models]]
id        = "gpt"
provider  = "openai"
api_model = "gpt-5"
tools     = false
`

func TestAIConfigValid(t *testing.T) {
	cfg, err := loadAI(t, aiValid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if d := cfg.AI.DefaultModel(); d == nil || d.ID != "gemini-flash" {
		t.Fatalf("DefaultModel = %+v, want gemini-flash", d)
	}
	haiku := cfg.AI.Model("claude-haiku")
	if haiku == nil || haiku.Label != "claude-haiku" {
		t.Fatalf("missing label should default to the id, got %+v", haiku)
	}
	if !haiku.UsesTools() {
		t.Error("tools absent should mean true")
	}
	if cfg.AI.Model("gpt").UsesTools() {
		t.Error("tools = false should be honoured")
	}
	if p, ok := cfg.AI.ProviderOf(haiku); !ok || p.Adapter != AdapterAnthropic || !p.BYO {
		t.Errorf("ProviderOf(haiku) = %+v, %v", p, ok)
	}
	if cfg.AI.Model("nope") != nil {
		t.Error("unknown id should be nil")
	}
}

func TestAIConfigLegacyGemini(t *testing.T) {
	cfg, err := loadAI(t, "gemini_api_key = \"legacy\"\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := cfg.AI.DefaultModel()
	if d == nil || d.APIModel != LegacyGeminiModel || !d.Instance || !d.UsesTools() {
		t.Fatalf("legacy default = %+v", d)
	}
	if p, _ := cfg.AI.ProviderOf(d); p.Adapter != AdapterGemini || p.Key != "legacy" {
		t.Fatalf("legacy provider = %+v", p)
	}
}

func TestAIConfigLegacyNotAppliedWithAISection(t *testing.T) {
	cfg, err := loadAI(t, "gemini_api_key = \"legacy\"\n"+aiValid)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.AI.Models) != 3 || cfg.AI.Model("gemini") != nil {
		t.Fatalf("an [ai] section must replace the legacy setup, got %d models", len(cfg.AI.Models))
	}
}

func TestAIConfigNone(t *testing.T) {
	cfg, err := loadAI(t, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AI.DefaultModel() != nil {
		t.Fatal("no gemini_api_key and no [ai]: no model, chat unavailable")
	}
}

func TestAIConfigInvalid(t *testing.T) {
	provider := "[ai.providers.p]\nadapter = \"anthropic\"\nkey = \"k\"\nbyo = true\n"
	model := func(fields string) string {
		return "[[ai.models]]\nid = \"m\"\nprovider = \"p\"\napi_model = \"x\"\n" + fields
	}
	cases := []struct {
		name, toml, want string
	}{
		{"unknown adapter", "[ai.providers.p]\nadapter = \"cohere\"\n", "unknown adapter"},
		{"openai without base_url", "[ai.providers.p]\nadapter = \"openai\"\n", "needs a base_url"},
		{"bad base_url", "[ai.providers.p]\nadapter = \"openai\"\nbase_url = \"ftp://x\"\n", "not an http(s) URL"},
		{"bad provider name", "[ai.providers.P_1]\nadapter = \"anthropic\"\n", "lowercase"},
		{"bad model id", provider + "[[ai.models]]\nid = \"Has Space\"\nprovider = \"p\"\napi_model = \"x\"\ninstance = true\ndefault = true\n", "lowercase"},
		{"duplicate id", provider + model("instance = true\ndefault = true\n") + model("instance = true\n"), "duplicate id"},
		{"unknown provider", provider + "[[ai.models]]\nid = \"m\"\nprovider = \"q\"\napi_model = \"x\"\n", "unknown provider"},
		{"no api_model", provider + "[[ai.models]]\nid = \"m\"\nprovider = \"p\"\ninstance = true\ndefault = true\n", "api_model is empty"},
		{"no default", provider + model("instance = true\n"), "exactly one model must be default, found 0"},
		{"two defaults", provider + model("instance = true\ndefault = true\n") + strings.Replace(model("instance = true\ndefault = true\n"), "id = \"m\"", "id = \"n\"", 1), "found 2"},
		{"default not instance", provider + model("default = true\n"), "default must be an instance model"},
		{"default premium", provider + model("instance = true\npremium = true\ndefault = true\n"), "default must be an instance model"},
		{"instance without key", "[ai.providers.p]\nadapter = \"anthropic\"\n" + model("instance = true\ndefault = true\n"), "has no key"},
		{"unusable model", "[ai.providers.p]\nadapter = \"anthropic\"\nkey = \"k\"\n" + model("instance = true\ndefault = true\n") + strings.Replace(model(""), "id = \"m\"", "id = \"n\"", 1), "can never be used"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadAI(t, tc.toml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestAIProviderKeyNotInJSON(t *testing.T) {
	cfg, err := loadAI(t, aiValid)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(cfg.AI.Providers["gemini"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "g-key") {
		t.Fatalf("provider key leaked into JSON: %s", b)
	}
}
