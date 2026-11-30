package chat

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// fakeGemini answers generateContent: a function call first, then text.
type fakeGemini struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	keys   []string
	bodies []map[string]any
	status int
}

func newFakeGemini(t *testing.T) *fakeGemini {
	f := &fakeGemini{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path+"?"+r.URL.RawQuery)
		f.keys = append(f.keys, r.Header.Get("X-Goog-Api-Key"))
		f.bodies = append(f.bodies, body)
		n := len(f.bodies)
		status := f.status
		f.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"code":429,"details":[{"retryDelay":"7s"}]}}`)
			return
		}
		if n == 1 {
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[
				{"functionCall":{"name":"count_instances","args":{"class_iri":"https://schema.org/Person"}},"thoughtSignature":"sig-g"}]}}],
				"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":5,"thoughtsTokenCount":3}}`)
			return
		}
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[
			{"text":"thinking…","thought":true},{"text":"There are 1234."}]}}],
			"usageMetadata":{"promptTokenCount":70,"candidatesTokenCount":6}}`)
	}))
	t.Cleanup(f.Close)
	old := geminiBaseURL
	geminiBaseURL = f.URL
	t.Cleanup(func() { geminiBaseURL = old })
	return f
}

func TestGeminiRunsTheToolLoop(t *testing.T) {
	f := newFakeGemini(t)
	tools := &fakeTools{result: `{"count":1234}`}
	out, used, err := ask(t, geminiAdapter{}, startParams{model: "gemini-test", key: "g-key", system: "sys", prompt: "How many?"}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if out != "There are 1234." {
		t.Errorf("answer = %q (thought parts must be skipped)", out)
	}
	if used != (usage{input: 120, output: 14}) {
		t.Errorf("usage = %+v", used)
	}
	// The configured model is in the path; the key is a header, never in the URL.
	if f.paths[0] != "/models/gemini-test:generateContent?" || f.keys[0] != "g-key" {
		t.Errorf("path %q, key %q", f.paths[0], f.keys[0])
	}
	if len(tools.calls) != 1 || tools.calls[0] != "count_instances" {
		t.Errorf("tool calls = %v", tools.calls)
	}
	// The model turn goes back with its thought signature; the result follows.
	contents := f.bodies[1]["contents"].([]any)
	modelTurn := contents[len(contents)-2].(map[string]any)["parts"].([]any)[0].(map[string]any)
	if modelTurn["thoughtSignature"] != "sig-g" {
		t.Errorf("thought signature not passed back: %v", modelTurn)
	}
	resp := contents[len(contents)-1].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if resp["name"] != "count_instances" || resp["response"].(map[string]any)["result"] != tools.result {
		t.Errorf("function response = %v", resp)
	}
}

func TestGeminiRateLimit(t *testing.T) {
	f := newFakeGemini(t)
	f.status = http.StatusTooManyRequests
	_, _, err := ask(t, geminiAdapter{}, startParams{model: "m", key: "k", prompt: "x"}, &fakeTools{})
	var e *Error
	if errorCode(err) != CodeRateLimited || !errors.As(err, &e) || e.RetryAfter != "7s" {
		t.Errorf("err = %v", err)
	}
}

// The instance default answers when the caller brings no key; an instance
// key problem is not blamed on the visitor.
func TestHandlerUsesTheDefaultModel(t *testing.T) {
	f := newFakeGemini(t)
	h := &handler{app: &config.ApplicationConfig{}, ai: chatConfig("g-instance"), run: (&fakeTools{}).run}
	rec := postChat(t, h.serve)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "There are 1234.") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(f.paths[0], "/models/gemini-test:") || f.keys[0] != "g-instance" {
		t.Errorf("path %q key %q", f.paths[0], f.keys[0])
	}
}
