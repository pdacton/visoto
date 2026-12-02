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

func TestLeakedToolCall(t *testing.T) {
	tools := []toolDecl{{name: "run_sparql_query"}, {name: "search_by_label"}}
	for text, want := range map[string]bool{
		`<invoke name="search_by_label"><parameters>…</parameters></invoke>`: true,
		"Ich führe aus:\n run_sparql_query(\n endpoint: \"LINDAS prod\")":    true,
		`{"name": "search_by_label", "arguments": {"text": "Bern"}}`:         true,
		"<tool_call>{…}</tool_call>":                                         true,
		"Glarus has 3 municipalities.":                                       false,
		"I used run_sparql_query to count them: 3.":                          false,
		"": false,
	} {
		if got := leakedToolCall(text, tools); got != want {
			t.Errorf("leakedToolCall(%q) = %v, want %v", text, got, want)
		}
	}
	if !mentionsTool("Ich rufe `run_sparql_query` auf.", tools) || mentionsTool("Glarus has 3.", tools) {
		t.Error("mentionsTool")
	}
	if leakedToolCall("<invoke name=\"x\">", nil) {
		t.Error("a model without tools has nothing to leak")
	}
}

// fakeReplies answers each POST with the next canned reply and records the
// request bodies.
func fakeReplies(t *testing.T, replies ...string) (*httptest.Server, *[]map[string]any) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		_, _ = io.WriteString(w, replies[min(len(bodies), len(replies))-1])
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func textReply(text string) string {
	b, _ := json.Marshal(text)
	return `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":` + string(b) + `}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
}

// Apertus's native block and <invoke> blocks run as real calls, with typed
// arguments, and the stored assistant message carries them.
func TestOpenAIRecoversLeakedToolCalls(t *testing.T) {
	for name, leaked := range map[string]string{
		"native": `Ich suche. <|tools_prefix|>[{"search_by_label": {"text": "Bern", "limit": 5}}]<|tools_suffix|>`,
		"invoke": "Ich suche. <invoke name=\"search_by_label\">\n<parameters>\n<parameter name=\"text\">Bern</parameter>\n<parameter name=\"limit\">5</parameter>\n</parameters>\n</invoke>",
		"json":   "Ich suche.\n```json\n{\"name\": \"search_by_label\", \"arguments\": {\"text\": \"Bern\", \"limit\": 5, \"type\": null}}\n```",
		"tags":   "Ich suche. <invoke name=\"search_by_label\"><parameters><text>Bern</text><limit>5</limit></parameters></invoke>",
	} {
		t.Run(name, func(t *testing.T) {
			first, _ := fakeReplies(t, textReply(leaked))
			p := startParams{baseURL: first.URL, model: "m", key: "k", prompt: "Bern?", tools: testDecls(t)}
			conv := openaiAdapter{}.start(p)
			tr, err := conv.turn(context.Background())
			if err != nil || len(tr.toolCalls) != 1 || tr.text != "Ich suche." {
				t.Fatalf("turn %+v, err %v", tr, err)
			}
			got := tr.toolCalls[0].args
			if _, null := got["type"]; null || got["text"] != "Bern" || got["limit"] != float64(5) && got["limit"] != 5 {
				t.Errorf("args = %#v", got)
			}
			srv, bodies := fakeReplies(t, textReply(leaked), textReply("Bern is a canton."))
			p.baseURL = srv.URL
			tools := &fakeTools{result: `{"results":[]}`}
			out, _, err := ask(t, openaiAdapter{}, p, tools)
			if err != nil || out != "Bern is a canton." || len(tools.calls) != 1 {
				t.Errorf("answer %q, calls %v, err %v", out, tools.calls, err)
			}
			msgs := (*bodies)[len(*bodies)-1]["messages"].([]any)
			asst := msgs[len(msgs)-2].(map[string]any)
			if calls, _ := asst["tool_calls"].([]any); len(calls) != 1 {
				t.Errorf("stored assistant message has no tool_calls: %v", asst)
			}
		})
	}
}

// A call the parser does not know (a pseudo-call line) gets one retry with a
// nudge; the retry's real call runs and both replies' tokens count.
func TestOpenAIRetriesUnparsedToolCall(t *testing.T) {
	srv, bodies := fakeReplies(t,
		textReply("Ich rufe auf: search_by_label(text: \"Bern\")"),
		`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"search_by_label","arguments":"{\"text\":\"Bern\"}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":3}}`,
		`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"Bern is a canton."}}],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
	)
	tools := &fakeTools{result: `{"results":[]}`}
	out, used, err := ask(t, openaiAdapter{}, startParams{baseURL: srv.URL, model: "m", key: "k", prompt: "Bern?"}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if out != "Bern is a canton." || len(tools.calls) != 1 || used != (usage{input: 60, output: 12}) {
		t.Errorf("answer %q, calls %v, usage %+v", out, tools.calls, used)
	}
	msgs := (*bodies)[1]["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["role"] != "user" || last["content"] != leakedToolCallNudge {
		t.Errorf("retry does not end with the nudge: %v", last)
	}
}

// After a tool result, an answer may name the tool it used: no retry.
func TestOpenAIAnswerNamingToolAfterResultsIsKept(t *testing.T) {
	n := 0
	replies := []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"search_by_label","arguments":"{}"}}]}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"search_by_label found Bern."}}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		_, _ = io.WriteString(w, replies[min(n, len(replies))-1])
	}))
	t.Cleanup(srv.Close)
	out, _, err := ask(t, openaiAdapter{}, startParams{baseURL: srv.URL, model: "m", key: "k", prompt: "Bern?"}, &fakeTools{})
	if err != nil || out != "search_by_label found Bern." || n != 2 {
		t.Errorf("answer %q, requests %d, err %v", out, n, err)
	}
}
