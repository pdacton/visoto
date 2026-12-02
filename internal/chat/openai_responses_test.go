package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// fakeResponses answers /v1/responses with canned replies in order, and
// /v1/models.
func fakeResponses(t *testing.T, replies ...string) (*httptest.Server, *[]map[string]any, *[]string) {
	var bodies []map[string]any
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") != "Bearer good" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"bad key","code":"invalid_api_key"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		_, _ = io.WriteString(w, replies[min(len(bodies), len(replies))-1])
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies, &calls
}

// A reasoning model calls a tool, then answers. The reasoning item goes back
// on the next call with its encrypted content, the tool result follows its
// call, nothing is stored at OpenAI, and both calls' tokens count.
func TestResponsesToolRoundTrip(t *testing.T) {
	srv, bodies, calls := fakeResponses(t,
		`{"status":"completed","output":[
			{"type":"reasoning","id":"rs_1","encrypted_content":"enc-1","summary":[]},
			{"type":"function_call","id":"fc_1","call_id":"call_1","name":"search_by_label","arguments":"{\"text\":\"Bern\"}"}],
			"usage":{"input_tokens":40,"output_tokens":4}}`,
		`{"status":"completed","output":[
			{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Bern is a canton."}]}],
			"usage":{"input_tokens":60,"output_tokens":6}}`)
	tools := &fakeTools{result: `{"results":[]}`}
	out, used, err := ask(t, openaiResponsesAdapter{}, startParams{
		baseURL: srv.URL + "/v1", model: "gpt-test", key: "k", system: "sys", prompt: "Bern?",
		history: []Message{{Role: "user", Content: "Hi"}, {Role: "assistant", Content: "Hello"}},
	}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if out != "Bern is a canton." || len(tools.calls) != 1 || used != (usage{input: 100, output: 10}) {
		t.Errorf("answer %q, calls %v, usage %+v", out, tools.calls, used)
	}
	if (*calls)[0] != "POST /v1/responses Bearer k" {
		t.Errorf("request %q", (*calls)[0])
	}
	first := (*bodies)[0]
	if first["store"] != false || first["instructions"] != "sys" || first["model"] != "gpt-test" {
		t.Errorf("first body: store %v, instructions %v, model %v", first["store"], first["instructions"], first["model"])
	}
	if inc, _ := first["include"].([]any); len(inc) != 1 || inc[0] != "reasoning.encrypted_content" {
		t.Errorf("include = %v", first["include"])
	}
	tool := first["tools"].([]any)[0].(map[string]any)
	if tool["type"] != "function" || tool["name"] != "list_prefixes" {
		t.Errorf("tool = %v", tool)
	}
	if n := len(first["input"].([]any)); n != 3 {
		t.Errorf("first input has %d items, want history 2 + prompt", n)
	}
	input := (*bodies)[1]["input"].([]any)
	reasoning := input[len(input)-3].(map[string]any)
	result := input[len(input)-1].(map[string]any)
	if reasoning["type"] != "reasoning" || reasoning["encrypted_content"] != "enc-1" {
		t.Errorf("reasoning item not passed back: %v", reasoning)
	}
	if result["type"] != "function_call_output" || result["call_id"] != "call_1" || result["output"] != tools.result {
		t.Errorf("tool result = %v", result)
	}
}

// The default base URL is OpenAI's; a refusal and a content filter map to
// CodeRefused; a bad key to CodeInvalidKey.
func TestResponsesErrorsAndDefaults(t *testing.T) {
	if (&responsesConversation{}).baseURL() != "https://api.openai.com/v1" {
		t.Error("default base URL")
	}
	for name, reply := range map[string]string{
		"refusal":        `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"no"}]}]}`,
		"content_filter": `{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[]}`,
	} {
		srv, _, _ := fakeResponses(t, reply)
		_, _, err := ask(t, openaiResponsesAdapter{}, startParams{baseURL: srv.URL + "/v1", model: "m", key: "k", prompt: "x"}, &fakeTools{})
		if errorCode(err) != CodeRefused {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	srv, _, _ := fakeResponses(t)
	p := config.AIProvider{Adapter: config.AdapterOpenAIResponses, BaseURL: srv.URL + "/v1"}
	if err := CheckKey(context.Background(), p, "good"); err != nil {
		t.Errorf("good key: %v", err)
	}
	if err := CheckKey(context.Background(), p, "bad"); errorCode(err) != CodeInvalidKey {
		t.Errorf("bad key: %v", err)
	}
}
