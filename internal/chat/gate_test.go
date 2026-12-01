package chat

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// pickConfig: Gemini (instance, default), a premium instance Claude, and a
// BYO-only Claude.
func pickConfig() *config.AIConfig {
	return &config.AIConfig{
		Providers: map[string]config.AIProvider{
			"gemini":    {Adapter: config.AdapterGemini, Key: "g-instance"},
			"anthropic": {Adapter: config.AdapterAnthropic, Key: "a-instance", BYO: true},
		},
		Models: []config.AIModel{
			{ID: "gemini", Provider: "gemini", APIModel: "gemini-test", Label: "Gemini", Instance: true, Default: true},
			{ID: "claude-premium", Provider: "anthropic", APIModel: "claude-p", Label: "Claude P", Instance: true, Premium: true},
			{ID: "claude-haiku", Provider: "anthropic", APIModel: "claude-haiku-5-5", Label: "Claude Haiku"},
		},
	}
}

func TestPick(t *testing.T) {
	cases := []struct {
		name            string
		gate            *fakeGate
		requested       string
		model, key      string
		notice, refusal string
	}{
		{"nothing requested → default", &fakeGate{}, "", "gemini", "g-instance", "", ""},
		{"BYO model with own key", ownKey("sk-u"), "claude-haiku", "claude-haiku", "sk-u", "", ""},
		{"BYO model without key → default + notice", &fakeGate{}, "claude-haiku", "gemini", "g-instance", "fallback:no_key", ""},
		{"premium model, free user → default + notice", &fakeGate{}, "claude-premium", "gemini", "g-instance", "fallback:premium", ""},
		{"premium model, premium user → instance key", &fakeGate{premium: true}, "claude-premium", "claude-premium", "a-instance", "", ""},
		// AG-20: the user's own key pays even where Visoto would.
		{"premium model, own key → own key wins", ownKey("sk-u"), "claude-premium", "claude-premium", "sk-u", "", ""},
		{"retired model → default + notice", &fakeGate{}, "gpt-9", "gemini", "g-instance", "fallback:retired", ""},
		{"sign-in required", &fakeGate{signIn: true}, "", "", "", "", "sign_in"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHandler(pickConfig(), tc.gate)
			ch, notice, refusal := h.pick(t.Context(), tc.requested)
			if refusal != tc.refusal || notice != tc.notice {
				t.Fatalf("notice %q refusal %q, want %q %q", notice, refusal, tc.notice, tc.refusal)
			}
			if tc.refusal != "" {
				return
			}
			if ch.model.ID != tc.model || ch.key != tc.key {
				t.Errorf("model %s key %s, want %s %s", ch.model.ID, ch.key, tc.model, tc.key)
			}
		})
	}
}

func TestOpenGate(t *testing.T) {
	h := newHandler(pickConfig(), nil) // nil gate → the open-source default
	h.gate = nil
	if ch, _, _ := h.pick(t.Context(), "claude-premium"); ch.model.ID != "gemini" {
		t.Errorf("open source must not serve a premium model: %s", ch.model.ID)
	}
	if _, notice, _ := h.pick(t.Context(), "claude-haiku"); notice != "fallback:no_key" {
		t.Errorf("open source has no own keys: %q", notice)
	}
}

func TestHandlerReportsModelKeyNoticeAndUsage(t *testing.T) {
	newFakeGemini(t)
	g := &fakeGate{}
	h := newHandler(pickConfig(), g)
	rec := postChat(t, h.serve, "claude-haiku")
	var resp ChatResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || resp.Model != "gemini" || resp.Key != "instance" || resp.Notice != "fallback:no_key" {
		t.Fatalf("%d %+v", rec.Code, resp)
	}
	if len(g.usage) != 2 || !g.usage[0].FirstStep || g.usage[1].FirstStep || g.usage[0].Input != 50 || g.usage[1].Model != "gemini" {
		t.Errorf("usage = %+v", g.usage)
	}
}

func TestHandlerSignInRefusal(t *testing.T) {
	h := newHandler(pickConfig(), &fakeGate{signIn: true})
	rec := postChat(t, h.serve, "")
	var resp ChatResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusUnauthorized || resp.Code != "sign_in" {
		t.Errorf("%d %+v", rec.Code, resp)
	}
}
