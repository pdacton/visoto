package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestSignerRoundTrip(t *testing.T) {
	s := newSigner()
	now := time.Unix(1_000_000, 0)
	tok, err := s.seal(stepState{Model: "m", Step: 2, Expires: now.Add(time.Minute).Unix(), Conv: json.RawMessage(`{"a":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.open(tok, now)
	if err != nil || st.Model != "m" || st.Step != 2 || string(st.Conv) != `{"a":1}` {
		t.Fatalf("open = %+v, %v", st, err)
	}
	if _, err := s.open(tok, now.Add(2*time.Minute)); err != errStateExpired {
		t.Errorf("expired token: %v", err)
	}
	if _, err := newSigner().open(tok, now); err != errStateInvalid {
		t.Errorf("another key: %v", err)
	}
	// Flip one byte of the payload: the signature no longer matches.
	payload, sig, _ := strings.Cut(tok, ".")
	raw, _ := b64.DecodeString(payload)
	raw[len(raw)-2] ^= 1
	if _, err := s.open(b64.EncodeToString(raw)+"."+sig, now); err != errStateInvalid {
		t.Errorf("tampered token: %v", err)
	}
	for _, bad := range []string{"", "x", "x.y", "." + sig} {
		if _, err := s.open(bad, now); err != errStateInvalid {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// stepThrough posts one step and returns the decoded response.
func stepThrough(t *testing.T, h *handler, body string) (int, ChatResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/chat", h.serve)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("POST", "/chat", strings.NewReader(body)))
	var resp ChatResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec.Code, resp
}

func stateBody(token string) string {
	b, _ := json.Marshal(ChatRequest{State: token})
	return string(b)
}

func TestHandlerStepsReportProgress(t *testing.T) {
	newFakeAnthropic(t)
	h := newHandler(chatConfig(""), ownKey("sk"))
	code, first := stepThrough(t, h, `{"message":"q","model":"claude-haiku"}`)
	if code != http.StatusOK || first.Status != "working" || first.State == "" ||
		len(first.Progress) != 1 || first.Progress[0] != "list_prefixes" {
		t.Fatalf("first step: %d %+v", code, first)
	}
	code, second := stepThrough(t, h, stateBody(first.State))
	if code != http.StatusOK || second.Status != "done" || !strings.Contains(second.Response, "[A](") {
		t.Fatalf("second step: %d %+v", code, second)
	}
}

func TestHandlerRefusesBadState(t *testing.T) {
	newFakeAnthropic(t)
	h := newHandler(chatConfig(""), ownKey("sk"))
	_, first := stepThrough(t, h, `{"message":"q","model":"claude-haiku"}`)

	if code, _ := stepThrough(t, h, stateBody(first.State+"x")); code != http.StatusConflict {
		t.Errorf("tampered: %d", code)
	}
	// The key that paid is gone: the prompt does not continue on the
	// instance's key (which this config does not even have).
	noKey := newHandler(chatConfig("g"), nil)
	noKey.sign = h.sign
	if code, _ := stepThrough(t, noKey, stateBody(first.State)); code != http.StatusConflict {
		t.Errorf("model or key changed: %d", code)
	}
	// Another caller cannot continue this prompt.
	mallory := ownKey("sk")
	mallory.subject = "mallory"
	other := newHandler(chatConfig(""), mallory)
	other.sign = h.sign
	if code, _ := stepThrough(t, other, stateBody(first.State)); code != http.StatusConflict {
		t.Errorf("other caller: %d", code)
	}
	// Expired.
	late := newHandler(chatConfig(""), ownKey("sk"))
	late.sign = h.sign
	late.now = func() time.Time { return time.Now().Add(stateTTL + time.Minute) }
	if code, _ := stepThrough(t, late, stateBody(first.State)); code != http.StatusConflict {
		t.Errorf("expired: %d", code)
	}
}

// A model that asks for tools every turn gets a final turn at the step cap:
// tools declared but tool_choice none, and the closing prompt after the
// tool results. A model that answers then gives the user that answer; one
// that still calls a tool ends in an error.
func TestHandlerStepCap(t *testing.T) {
	for _, obeys := range []bool{true, false} {
		var last map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			last = body
			if obeys && body["tool_choice"] != nil {
				_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"Partial answer."}],"stop_reason":"end_turn","usage":{}}`)
				return
			}
			_, _ = io.WriteString(w, `{"content":[{"type":"tool_use","id":"t","name":"list_prefixes","input":{}}],"stop_reason":"tool_use","usage":{}}`)
		}))
		old := anthropicBaseURL
		anthropicBaseURL = srv.URL

		h := newHandler(chatConfig(""), ownKey("sk"))
		body := `{"message":"q","model":"claude-haiku"}`
		for i := 1; i <= maxAgenticIterations; i++ {
			code, resp := stepThrough(t, h, body)
			if i < maxAgenticIterations {
				if resp.Status != "working" || last["tool_choice"] != nil {
					t.Fatalf("step %d: %d %+v, tool_choice %v", i, code, resp, last["tool_choice"])
				}
				body = stateBody(resp.State)
				continue
			}
			if tc, _ := last["tool_choice"].(map[string]any); tc["type"] != "none" || last["tools"] == nil {
				t.Errorf("final turn: tool_choice %v, tools declared %v", last["tool_choice"], last["tools"] != nil)
			}
			msgs := last["messages"].([]any)
			final := msgs[len(msgs)-1].(map[string]any)
			blocks := final["content"].([]any)
			if final["role"] != "user" || blocks[len(blocks)-1].(map[string]any)["text"] != finalTurnPrompt ||
				blocks[0].(map[string]any)["type"] != "tool_result" {
				t.Errorf("final user turn = %v", final)
			}
			switch {
			case obeys && (code != http.StatusOK || resp.Status != "done" || resp.Response != "Partial answer."):
				t.Errorf("obeying model at the cap: %d %+v", code, resp)
			case !obeys && (code != http.StatusInternalServerError || resp.Error == ""):
				t.Errorf("model still calling tools at the cap: %d %+v", code, resp)
			}
		}
		anthropicBaseURL = old
		srv.Close()
	}
}
