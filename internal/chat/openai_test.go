package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// fakeOpenAI answers /chat/completions (a tool call, then text) and /models.
type fakeOpenAI struct {
	*httptest.Server
	mu      sync.Mutex
	bodies  []map[string]any
	auth    []string
	status  int
	errBody string
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	f := &fakeOpenAI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.auth = append(f.auth, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			f.bodies = append(f.bodies, body)
		}
		n, status := len(f.bodies), f.status
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, f.errBody)
			return
		}
		switch {
		case r.URL.Path == "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-test"}]}`)
		case n == 1:
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
				"tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_by_label","arguments":"{\"text\":\"Bern\"}"},
				"extra_content":{"google":{"thought_signature":"sig-o"}}}]}}],
				"usage":{"prompt_tokens":40,"completion_tokens":4}}`)
		default:
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"Bern is a canton."}}],
				"usage":{"prompt_tokens":60,"completion_tokens":6}}`)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestOpenAIRunsTheToolLoop(t *testing.T) {
	f := newFakeOpenAI(t)
	tools := &fakeTools{result: `[{"label":"Bern"}]`}
	out, used, err := ask(t, openaiAdapter{}, startParams{
		baseURL: f.URL + "/v1", model: "gpt-test", key: "sk-o", system: "sys", prompt: "Bern?",
		history: []Message{{Role: "user", Content: "hi"}, {Role: "assistant", Content: "hello"}},
	}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if out != "Bern is a canton." || used != (usage{input: 100, output: 10}) {
		t.Errorf("answer %q, usage %+v", out, used)
	}
	if len(tools.calls) != 1 || tools.calls[0] != "search_by_label" {
		t.Errorf("tool calls = %v", tools.calls)
	}
	if f.auth[0] != "POST /v1/chat/completions Bearer sk-o" {
		t.Errorf("request = %q", f.auth[0])
	}
	first := f.bodies[0]
	msgs := first["messages"].([]any)
	if first["model"] != "gpt-test" || msgs[0].(map[string]any)["role"] != "system" || len(msgs) != 4 {
		t.Errorf("first request: model %v, %d messages", first["model"], len(msgs))
	}
	tl := first["tools"].([]any)[0].(map[string]any)
	if tl["type"] != "function" || tl["function"].(map[string]any)["parameters"] == nil {
		t.Errorf("tool = %v", tl)
	}
	// The assistant message goes back as received — extra_content included —
	// followed by the tool result for its call id.
	msgs = f.bodies[1]["messages"].([]any)
	asst := msgs[len(msgs)-2].(map[string]any)
	tc := asst["tool_calls"].([]any)[0].(map[string]any)
	if tc["extra_content"] == nil {
		t.Errorf("extra_content dropped: %v", asst)
	}
	res := msgs[len(msgs)-1].(map[string]any)
	if res["role"] != "tool" || res["tool_call_id"] != "call_1" || res["content"] != tools.result {
		t.Errorf("tool result = %v", res)
	}
}

func TestOpenAIErrorCodes(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{401, `{"error":{"code":"invalid_api_key","message":"Incorrect API key"}}`, CodeInvalidKey},
		{404, `{"error":{"code":"model_not_found","message":"The model does not exist"}}`, CodeNoModelAccess},
		{429, `{"error":{"code":"insufficient_quota","type":"insufficient_quota","message":"quota"}}`, CodeSpendingLimit},
		{429, `{"error":{"code":"rate_limit_exceeded","message":"slow"}}`, CodeRateLimited},
		{400, `{"error":{"message":"bad"}}`, CodeProvider},
	}
	for _, tc := range cases {
		f := newFakeOpenAI(t)
		f.status, f.errBody = tc.status, tc.body
		_, _, err := ask(t, openaiAdapter{}, startParams{baseURL: f.URL, model: "m", key: "k", prompt: "x"}, &fakeTools{})
		if got := errorCode(err); got != tc.want {
			t.Errorf("%d %s: %q, want %q", tc.status, tc.body, got, tc.want)
		}
	}
}

func TestCheckKey(t *testing.T) {
	f := newFakeOpenAI(t)
	p := config.AIProvider{Adapter: config.AdapterOpenAI, BaseURL: f.URL + "/v1"}
	if err := CheckKey(context.Background(), p, "sk-good"); err != nil || f.auth[0] != "GET /v1/models Bearer sk-good" {
		t.Fatalf("good key: %v, %v", err, f.auth)
	}
	f.status, f.errBody = 401, `{"error":{"code":"invalid_api_key"}}`
	if err := CheckKey(context.Background(), p, "bad"); errorCode(err) != CodeInvalidKey {
		t.Errorf("bad key: %v", err)
	}

	a := newFakeAnthropic(t)
	a.status = http.StatusUnauthorized
	if err := CheckKey(context.Background(), config.AIProvider{Adapter: config.AdapterAnthropic}, "bad"); errorCode(err) != CodeInvalidKey {
		t.Errorf("anthropic bad key: %v", err)
	}
}
