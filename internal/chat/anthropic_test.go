package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/pdacton/visoto/internal/config"
)

// fakeAnthropic answers /v1/messages: a tool call first, then text.
type fakeAnthropic struct {
	*httptest.Server
	mu        sync.Mutex
	bodies    []map[string]any
	keys      []string
	betas     []string
	status    int
	errBody   string
	failFirst int
	failed    bool
}

func newFakeAnthropic(t *testing.T) *fakeAnthropic {
	f := &fakeAnthropic{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.keys = append(f.keys, r.Header.Get("X-Api-Key")+"|"+r.Header.Get("Anthropic-Version")+"|"+r.Header.Get("Authorization"))
		f.betas = append(f.betas, r.Header.Get("Anthropic-Beta"))
		status := f.status
		if f.failFirst != 0 {
			status, f.failFirst = f.failFirst, 0
			f.bodies = f.bodies[:0] // the retried request is logged again
			f.failed = true
		}
		n := len(f.bodies)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			body := f.errBody
			if body == "" {
				body = `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`
			}
			_, _ = io.WriteString(w, body)
			return
		}
		if n == 1 {
			_, _ = io.WriteString(w, `{"id":"m1","type":"message","role":"assistant",
				"content":[{"type":"thinking","thinking":"","signature":"sig-123"},{"type":"tool_use","id":"tu1","name":"list_prefixes","input":{}}],
				"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":2}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"m2","type":"message","role":"assistant",
			"content":[{"type":"text","text":"See <a href=\"https://ex.test/a\">A</a>."}],
			"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":5}}`)
	}))
	t.Cleanup(f.Close)
	old := anthropicBaseURL
	anthropicBaseURL = f.URL
	t.Cleanup(func() { anthropicBaseURL = old })
	return f
}

// fakeTools is the MCP host: two tools, each call answered with a fixed
// result and recorded.
type fakeTools struct {
	calls  []string
	result string
}

func (f *fakeTools) ChatTools(context.Context) ([]mcp.Tool, error) {
	return []mcp.Tool{
		mcp.NewTool("list_prefixes", mcp.WithDescription("List prefixes.")),
		mcp.NewTool("search_by_label", mcp.WithDescription("Search labels."),
			mcp.WithString("text", mcp.Required(), mcp.Description("Search text.")),
			mcp.WithNumber("limit", mcp.DefaultNumber(50))),
	}, nil
}

func (f *fakeTools) ChatCall(_ context.Context, name string, _ map[string]any) (string, bool) {
	f.calls = append(f.calls, name)
	return f.result, false
}

func testDecls(t *testing.T) []toolDecl {
	t.Helper()
	d, err := toolDecls(context.Background(), &fakeTools{}, tier{tools: []string{"list_prefixes", "search_by_label"}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// ask runs a prompt step by step the way the handler does, saving and
// resuming the conversation between steps, as the browser round trip would.
func ask(t *testing.T, ad adapter, p startParams, tools *fakeTools) (string, usage, error) {
	t.Helper()
	if p.tools == nil {
		p.tools = testDecls(t)
	}
	conv := ad.start(p)
	var total usage
	for range basicTier.maxSteps {
		r, err := step(context.Background(), conv, tools.ChatCall, 1<<10)
		total.add(r.usage)
		if err != nil || r.done {
			return r.answer, total, err
		}
		state, err := conv.state()
		if err != nil {
			t.Fatal(err)
		}
		if conv, err = ad.resume(p, state); err != nil {
			t.Fatal(err)
		}
	}
	return "", total, providerError(CodeProvider, "too many steps")
}

func TestAnthropicRunsTheToolLoop(t *testing.T) {
	f := newFakeAnthropic(t)
	tools := &fakeTools{result: "PREFIX schema: <https://schema.org/>"}
	out, used, err := ask(t, anthropicAdapter{}, startParams{
		model: "claude-haiku-5-5", key: "sk-test", system: "sys", prompt: "What prefixes?",
		history: []Message{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}},
	}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if out != "See [A](/resource?iri=https%3A%2F%2Fex.test%2Fa)." {
		t.Errorf("answer = %q", out)
	}
	if used != (usage{input: 30, output: 7}) {
		t.Errorf("usage = %+v, want the sum of both turns", used)
	}
	if len(tools.calls) != 1 || tools.calls[0] != "list_prefixes" {
		t.Errorf("tool calls = %v", tools.calls)
	}
	if len(f.bodies) != 2 {
		t.Fatalf("%d requests, want 2", len(f.bodies))
	}
	first := f.bodies[0]
	// The configured model is what goes on the wire (roadmap 1.2).
	if first["model"] != "claude-haiku-5-5" || systemText(first) != "sys" || first["fallbacks"] != "default" ||
		f.keys[0] != "sk-test|2023-06-01|" || !strings.Contains(f.betas[0], "server-side-fallback-2026-07-01") {
		t.Errorf("first request: model=%v system=%v fallbacks=%v key=%q beta=%q", first["model"], first["system"], first["fallbacks"], f.keys[0], f.betas[0])
	}
	if eff := first["output_config"].(map[string]any)["effort"]; eff != "medium" {
		t.Errorf("effort = %v", eff)
	}
	if tools := first["tools"].([]any); len(tools) != len(testDecls(t)) {
		t.Errorf("%d tools offered, want %d", len(tools), len(testDecls(t)))
	}
	// The second request carries the assistant's tool_use and our tool_result.
	msgs := f.bodies[1]["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	block := last["content"].([]any)[0].(map[string]any)
	if last["role"] != "user" || block["type"] != "tool_result" || block["tool_use_id"] != "tu1" ||
		block["is_error"] != false || block["content"] != tools.result {
		t.Errorf("tool result turn = %v", last)
	}
	prev := msgs[len(msgs)-2].(map[string]any)
	thinking := prev["content"].([]any)[0].(map[string]any)
	if prev["role"] != "assistant" || thinking["type"] != "thinking" || thinking["signature"] != "sig-123" {
		t.Errorf("assistant turn not passed back unchanged: %v", prev)
	}
}

func TestAnthropicWithoutTools(t *testing.T) {
	f := newFakeAnthropic(t)
	conv := anthropicAdapter{}.start(startParams{model: "m", key: "k", prompt: "x"})
	if _, err := conv.turn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.bodies[0]["tools"]; ok {
		t.Error("a model with tools = false must not be offered tools")
	}
}

func TestAnthropicRetriesOnceOnServerError(t *testing.T) {
	f := newFakeAnthropic(t)
	f.failFirst = http.StatusInternalServerError
	if _, _, err := ask(t, anthropicAdapter{}, startParams{model: "m", key: "sk", prompt: "x"}, &fakeTools{}); err != nil {
		t.Fatalf("after one 500: %v", err)
	}
	if !f.failed || len(f.bodies) != 2 { // after the 500: tool_use, text
		t.Errorf("failed=%v, %d requests after it, want 2", f.failed, len(f.bodies))
	}
}

func TestAnthropicErrorCodes(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, CodeInvalidKey},
		{404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`, CodeNoModelAccess},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`, CodeSpendingLimit},
		{429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, CodeRateLimited},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`, CodeProvider},
	}
	for _, tc := range cases {
		f := newFakeAnthropic(t)
		f.status, f.errBody = tc.status, tc.body
		_, _, err := ask(t, anthropicAdapter{}, startParams{model: "m", key: "k", prompt: "x"}, &fakeTools{})
		if got := errorCode(err); got != tc.want {
			t.Errorf("%d %s: code %q, want %q (%v)", tc.status, tc.body, got, tc.want, err)
		}
	}
}

func chatConfig(geminiKey string) *config.AIConfig {
	ai := &config.AIConfig{
		Providers: map[string]config.AIProvider{
			"anthropic": {Adapter: config.AdapterAnthropic, BYO: true},
		},
		Models: []config.AIModel{{ID: "claude-haiku", Provider: "anthropic", APIModel: "claude-haiku-5-5", Label: "Claude Haiku"}},
	}
	if geminiKey != "" {
		ai.Providers["gemini"] = config.AIProvider{Adapter: config.AdapterGemini, Key: geminiKey}
		ai.Models = append(ai.Models, config.AIModel{ID: "gemini", Provider: "gemini", APIModel: "gemini-test", Label: "Gemini", Instance: true, Default: true})
	}
	return ai
}

// fakeGate grants by stored keys and a premium flag, like the commercial
// edition's gate; it records usage and names the caller.
type fakeGate struct {
	keys    map[string]string // provider → the caller's own key
	premium bool
	signIn  bool // the chat needs an account and the caller has none
	subject string
	usage   []Usage
}

func (g *fakeGate) Grant(_ context.Context, m ModelInfo) (string, bool, string) {
	if g.signIn {
		return "", false, ReasonSignIn
	}
	if k := g.keys[m.Provider]; k != "" && m.BYO {
		return k, true, ""
	}
	if !m.Instance {
		return "", false, ReasonNoKey
	}
	if m.Premium && !g.premium {
		return "", false, ReasonPremium
	}
	return "", true, ""
}

func (g *fakeGate) Record(_ context.Context, u Usage) { g.usage = append(g.usage, u) }
func (g *fakeGate) Subject(context.Context) string    { return g.subject }

func newHandler(ai *config.AIConfig, gate Gate) *handler {
	return &handler{app: &config.ApplicationConfig{}, ai: ai, tools: &fakeTools{}, gate: func() Gate { return gate }, sign: newSigner(), now: time.Now}
}

// postChat posts a prompt and follows the state tokens until the answer (or
// an error), as chat.js does; it returns the last response.
func postChat(t *testing.T, h gin.HandlerFunc, model string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/chat", h)
	first, _ := json.Marshal(ChatRequest{Message: "q", Model: model})
	body := string(first)
	for range fullTier.maxSteps + 1 {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("POST", "/chat", strings.NewReader(body)))
		var resp ChatResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if resp.Status != "working" {
			return rec
		}
		b, _ := json.Marshal(ChatRequest{State: resp.State})
		body = string(b)
	}
	t.Fatal("no answer within the step cap")
	return nil
}

// systemText is the system prompt of a captured request, "" unless it is one
// block that ends the cached prefix.
func systemText(body map[string]any) string {
	blocks, _ := body["system"].([]any)
	if len(blocks) != 1 {
		return ""
	}
	b := blocks[0].(map[string]any)
	if b["cache_control"] == nil {
		return ""
	}
	return b["text"].(string)
}

func ownKey(key string) *fakeGate {
	return &fakeGate{keys: map[string]string{"anthropic": key}}
}

// The caller's own key runs the configured Anthropic model, even when the
// instance has no Gemini key.
func TestHandlerUsesTheCallersKey(t *testing.T) {
	f := newFakeAnthropic(t)
	h := newHandler(chatConfig(""), ownKey("sk-own"))
	rec := postChat(t, h.serve, "claude-haiku")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "[A](/resource?iri=") {
		t.Fatalf("own key: %d %s", rec.Code, rec.Body.String())
	}
	if f.bodies[0]["model"] != "claude-haiku-5-5" || !strings.HasPrefix(f.keys[0], "sk-own|") {
		t.Errorf("model %v, key %q", f.bodies[0]["model"], f.keys[0])
	}

	h = newHandler(chatConfig(""), nil)
	if rec := postChat(t, h.serve, "claude-haiku"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"no_key"`) {
		t.Errorf("no instance model and no own key: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHandlerRejectedOwnKeyIsNamed(t *testing.T) {
	f := newFakeAnthropic(t)
	f.status = http.StatusUnauthorized
	h := newHandler(chatConfig(""), ownKey("bad"))
	rec := postChat(t, h.serve, "claude-haiku")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Your API key for Claude Haiku was rejected") {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestCapToolResult(t *testing.T) {
	const limit = 1000
	short := "small"
	if capToolResult(short, limit) != short {
		t.Error("a small result must pass unchanged")
	}
	long := strings.Repeat("é", limit) // 2 bytes per rune
	out := capToolResult(long, limit)
	if !strings.Contains(out, "[truncated: the tool returned") || len(out) > limit+200 {
		t.Errorf("len %d, tail %q", len(out), out[len(out)-80:])
	}
	if !strings.HasPrefix(out, "é") || strings.Contains(out[:limit-1], "�") {
		t.Error("cut must fall on a rune boundary")
	}
}

func TestToolDeclsFromTheMCPServer(t *testing.T) {
	d := testDecls(t)
	if len(d) != 2 || d[0].name != "list_prefixes" {
		t.Fatalf("decls = %+v", d)
	}
	if d[0].schema["type"] != "object" || d[0].schema["properties"] == nil {
		t.Errorf("a tool without parameters still needs an object schema: %v", d[0].schema)
	}
	props := d[1].schema["properties"].(map[string]any)
	if props["text"].(map[string]any)["type"] != "string" || d[1].schema["required"].([]any)[0] != "text" {
		t.Errorf("schema = %v", d[1].schema)
	}
	// Gemini's native API rejects keywords such as "default".
	g := geminiSchema(d[1].schema)
	if _, ok := g["properties"].(map[string]any)["limit"].(map[string]any)["default"]; ok {
		t.Errorf("gemini schema kept default: %v", g)
	}
}
