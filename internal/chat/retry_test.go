package chat

import (
	"context"
	"encoding/json"
	"testing"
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
