package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/config"
)

// scriptedConv answers turn with the queued errors, then a text answer.
type scriptedConv struct {
	errs  []error
	calls int
}

func (c *scriptedConv) turn(context.Context) (turn, error) {
	c.calls++
	if len(c.errs) > 0 {
		err := c.errs[0]
		c.errs = c.errs[1:]
		return turn{}, err
	}
	return turn{text: "answer"}, nil
}
func (c *scriptedConv) addResults([]toolResult)         {}
func (c *scriptedConv) state() (json.RawMessage, error) { return nil, nil }
func (c *scriptedConv) finalTurn()                      {}

func TestStepRetriesAnOverloadedProviderOnce(t *testing.T) {
	old := overloadRetryDelay
	overloadRetryDelay = 0
	t.Cleanup(func() { overloadRetryDelay = old })
	busy := func() error { return geminiError(503, []byte(`{"error":{"code":503,"status":"UNAVAILABLE"}}`)) }

	c := &scriptedConv{errs: []error{busy()}}
	if r, err := step(context.Background(), c, nil, 1<<10); err != nil || !r.done || c.calls != 2 {
		t.Fatalf("one 503: done=%v err=%v calls=%d", r.done, err, c.calls)
	}
	c = &scriptedConv{errs: []error{busy(), busy()}}
	if _, err := step(context.Background(), c, nil, 1<<10); err == nil || c.calls != 2 {
		t.Fatalf("two 503s: err=%v calls=%d, want an error after 2 calls", err, c.calls)
	}
	c = &scriptedConv{errs: []error{geminiError(500, []byte("boom"))}}
	if _, err := step(context.Background(), c, nil, 1<<10); err == nil || c.calls != 1 {
		t.Fatalf("500: err=%v calls=%d, want no retry", err, c.calls)
	}
	if !isOverloaded(anthropicError(529, []byte(`{"error":{"type":"overloaded_error","message":"Overloaded"}}`))) {
		t.Error("anthropic 529 is not marked overloaded")
	}
}

// Each failure reaches the browser under a code and message that tell the
// visitor roughly what went wrong, never the provider's own text.
func TestFailuresTellTheVisitorWhatWentWrong(t *testing.T) {
	gin.SetMode(gin.TestMode)
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer slow.Close()
	_, timeout := (&http.Client{Timeout: 20 * time.Millisecond}).Get(slow.URL)
	gone := httptest.NewServer(nil)
	gone.Close()
	_, refused := http.Get(gone.URL)

	ch := choice{model: &config.AIModel{ID: "m", Label: "Gemini"}}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{geminiError(503, []byte("SECRET high demand")), 503, CodeOverloaded},
		{transportError("gemini", timeout), 504, CodeTimeout},
		{transportError("gemini", refused), 502, CodeUnreachable},
		{providerError(CodeNoAnswer, "SECRET"), 500, CodeNoAnswer},
		{geminiError(500, []byte("SECRET")), 502, CodeProvider},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		(&handler{}).fail(c, ch, tc.err)
		var got ChatResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != tc.status || got.Code != tc.code || got.Model != "m" || !strings.Contains(got.Error, "Gemini") || strings.Contains(got.Error, "SECRET") {
			t.Errorf("%v: status %d, body %+v; want %d %s", tc.err, w.Code, got, tc.status, tc.code)
		}
	}
	if err := transportError("gemini", context.Canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("a visitor who left became %v", err)
	}
}
