package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/logger"
)

// An adapter speaks one provider wire format (architecture §3): "anthropic"
// (Messages API) and "gemini" (native API) today, the OpenAI-compatible one
// next. The tool loop, the prompt and the post-processing are shared; an
// adapter only turns one model call into a turn.

// adapter starts a conversation: one in-flight prompt on one model.
type adapter interface {
	start(p startParams) conversation
	// resume rebuilds a conversation from its state(); p supplies what is not
	// in the state and may differ per step (model name, key, base URL).
	resume(p startParams, state json.RawMessage) (conversation, error)
	// testKey checks a key with a free call (listing the models), so a bad
	// key is caught when it is saved, not at the first question (AG-26).
	testKey(ctx context.Context, baseURL, key string) error
}

// startParams is everything a conversation needs from the request.
type startParams struct {
	baseURL string // provider API root; "" = the adapter's public default
	model   string // the provider's model name (config api_model)
	key     string // the key that pays: the instance's or the caller's
	system  string
	history []Message
	prompt  string
	effort  string     // the tier's reasoning effort; adapters without one ignore it
	tools   []toolDecl // nil when the model is configured with tools = false
}

// conversation keeps the provider-specific message list, so a model turn goes
// back exactly as it came (Anthropic thinking blocks, Gemini thought
// signatures).
type conversation interface {
	turn(ctx context.Context) (turn, error)
	addResults(results []toolResult)
	// state is everything needed to resume: the provider's message list as
	// it stands, system prompt and tools included.
	state() (json.RawMessage, error)
	// finalTurn makes the next turn the last: tools stay declared (the
	// history holds calls to them) but may not be called, and the model is
	// told to answer from what it found.
	finalTurn()
}

// finalTurnPrompt closes a prompt that used up its tool rounds.
const finalTurnPrompt = "You have used all tool rounds for this question. Answer now from the tool results above, " +
	"without calling any tool. If they are not enough, say briefly what you found and what is missing."

// turn is one model call's outcome.
type turn struct {
	text      string
	toolCalls []toolCall
	usage     usage
}

type toolCall struct {
	id   string // provider call id ("" for Gemini, which matches by name)
	name string
	args map[string]any
}

type toolResult struct {
	call    toolCall
	content string
	isError bool
}

// usage is token counts as the provider reports them (AG-31). cached is the
// part of input the provider served from its prompt cache.
type usage struct {
	input, output, cached int
}

func (u *usage) add(o usage) {
	u.input += o.input
	u.output += o.output
	u.cached += o.cached
}

// adapters by config adapter name.
var adapters = map[string]adapter{
	config.AdapterAnthropic: anthropicAdapter{},
	config.AdapterGemini:    geminiAdapter{},
	config.AdapterOpenAI:    openaiAdapter{},

	config.AdapterOpenAIResponses: openaiResponsesAdapter{},
}

// CheckKey tests key against provider with a free call: nil when it works,
// an *Error (CodeInvalidKey for a rejected key) otherwise.
func CheckKey(ctx context.Context, provider config.AIProvider, key string) error {
	ad, ok := adapters[provider.Adapter]
	if !ok {
		return providerError(CodeProvider, "unknown adapter %q", provider.Adapter)
	}
	return ad.testKey(ctx, provider.BaseURL, key)
}

// Error is a provider failure in one of a few codes every adapter maps its
// errors onto (AG-22), so the handler can answer without knowing the
// provider.
type Error struct {
	Code       string
	Detail     string // for the log; never shown to the user
	RetryAfter string // CodeRateLimited: the provider's hint, e.g. "2s"; may be ""
}

const (
	CodeInvalidKey    = "invalid_key"     // the provider rejected the key
	CodeNoModelAccess = "no_model_access" // the key cannot use this model, or it does not exist
	CodeSpendingLimit = "spending_limit"  // the account's credit or spending limit is used up
	CodeRateLimited   = "rate_limited"    // too many requests; RetryAfter may say when
	CodeRefused       = "refused"         // the model declined to answer
	CodeOverloaded    = "overloaded"      // the provider is too busy right now, also after a retry
	CodeTimeout       = "timeout"         // the provider did not answer in time
	CodeUnreachable   = "unreachable"     // no connection to the provider
	CodeNoAnswer      = "no_answer"       // the model ended without an answer
	CodeProvider      = "provider_error"  // anything else
)

func (e *Error) Error() string { return "ai provider: " + e.Code + ": " + e.Detail }

func providerError(code, format string, a ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, a...)}
}

// overloadedError marks a provider's "too busy right now" answer (HTTP 503,
// Anthropic's 529), which step retries once.
func overloadedError(status int, format string, a ...any) error {
	code := CodeProvider
	if status == http.StatusServiceUnavailable || status == 529 {
		code = CodeOverloaded
	}
	return providerError(code, format, a...)
}

func isOverloaded(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == CodeOverloaded
}

// transportError is a call that got no complete answer: too slow, or no
// connection. A visitor who left (context.Canceled) is no provider failure and
// stays recognizable as such.
func transportError(provider string, err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	code := CodeUnreachable
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		code = CodeTimeout
	}
	return providerError(code, "%s: %v", provider, err)
}

// overloadRetryDelay is the pause before step retries an overloaded turn.
var overloadRetryDelay = 2 * time.Second

// errorCode is err's code, CodeProvider for an error that has none.
func errorCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeProvider
}

// capToolResult truncates s to limit bytes on a rune boundary (AG-29) and says
// so, so the model knows the result is partial. A result is sent again with
// every later turn of the prompt, so its size counts several times.
func capToolResult(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + fmt.Sprintf("\n[truncated: the tool returned %d bytes, only the first %d are shown — narrow the query]", len(s), cut)
}

// toolRunner executes one tool call; a step never sees how.
type toolRunner func(ctx context.Context, name string, args map[string]any) (content string, isError bool)

// stepResult is one model turn's outcome for the browser (architecture §4).
type stepResult struct {
	done     bool
	answer   string   // done: the post-processed answer
	progress []string // not done: the tools this turn ran, for the progress lines
	usage    usage
}

// step runs one model turn on conv and, when the model asks for tools, runs
// them and adds their results, each capped at limit bytes — the unit of work of one /api/chat request.
func step(ctx context.Context, conv conversation, run toolRunner, limit int) (stepResult, error) {
	t, err := conv.turn(ctx)
	if isOverloaded(err) {
		logger.Get().Info("chat: provider overloaded, retrying once", slog.String("error", err.Error()))
		select {
		case <-ctx.Done():
			return stepResult{}, ctx.Err()
		case <-time.After(overloadRetryDelay):
		}
		t, err = conv.turn(ctx)
	}
	if err != nil {
		return stepResult{}, err
	}
	r := stepResult{usage: t.usage}
	if len(t.toolCalls) == 0 {
		if t.text == "" {
			return r, providerError(CodeNoAnswer, "empty response")
		}
		r.done, r.answer = true, transformIRIsToLinks(convertHTMLLinksToMarkdown(t.text))
		return r, nil
	}
	results := make([]toolResult, 0, len(t.toolCalls))
	for _, call := range t.toolCalls {
		logger.Get().Debug("calling MCP tool", slog.String("tool", call.name))
		content, isError := run(ctx, call.name, call.args)
		results = append(results, toolResult{call: call, content: capToolResult(content, limit), isError: isError})
		r.progress = append(r.progress, call.name)
	}
	conv.addResults(results)
	return r, nil
}
