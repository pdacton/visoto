package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// The Anthropic adapter: the Messages API.
//
// A small client over the wire format rather than the official Go SDK: the
// chat needs one endpoint, and the SDK's generated package needs ~2.3 GB of
// RAM to compile, which stalled image builds on the production host. Keep
// this to the documented wire format (https://docs.anthropic.com/en/api/messages).

const (
	anthropicVersion = "2023-06-01"
	// A refusal is re-served by a model the API picks per refusal category.
	anthropicFallbackBeta = "server-side-fallback-2026-07-01"
	anthropicTimeout      = 120 * time.Second
	anthropicMaxBody      = 8 << 20
	anthropicMaxTokens    = 16000
)

// anthropicBaseURL is the public API root; a provider base_url overrides it
// and tests point it at a fake.
var anthropicBaseURL = "https://api.anthropic.com"

var anthropicHTTP = &http.Client{Timeout: anthropicTimeout}

// ---- wire format ----

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

// anthropicMessage is one turn. Content is kept as raw blocks so an assistant
// turn goes back exactly as it came (thinking blocks included): the
// conversation stays append-only.
type anthropicMessage struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type anthropicRequest struct {
	Model        string             `json:"model"`
	MaxTokens    int                `json:"max_tokens"`
	System       []anthropicText    `json:"system,omitempty"`
	Messages     []anthropicMessage `json:"messages"`
	Tools        []anthropicTool    `json:"tools,omitempty"`
	ToolChoice   map[string]any     `json:"tool_choice,omitempty"`
	OutputConfig map[string]any     `json:"output_config,omitempty"`
	Fallbacks    string             `json:"fallbacks,omitempty"`
	// CacheControl caches the conversation up to its last block, so each turn
	// of the tool loop pays full price only for what the last one added.
	CacheControl *anthropicCache `json:"cache_control,omitempty"`
}

type anthropicCache struct {
	Type string `json:"type"`
}

// anthropicText is a system block. The one breakpoint on it caches the tools
// and the system prompt, which every visitor of an endpoint shares.
type anthropicText struct {
	Type         string          `json:"type"`
	Text         string          `json:"text"`
	CacheControl *anthropicCache `json:"cache_control,omitempty"`
}

var anthropicEphemeral = &anthropicCache{Type: "ephemeral"}

type anthropicResponse struct {
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      struct {
		// input_tokens leaves out what was written to or read from the cache.
		InputTokens  int `json:"input_tokens"`
		CacheWritten int `json:"cache_creation_input_tokens"`
		CacheRead    int `json:"cache_read_input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// anthropicBlock is the part of a content block the adapter reads.
type anthropicBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func textBlock(s string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"type": "text", "text": s})
	return b
}

func toolResultBlock(id, content string, isError bool) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "tool_result", "tool_use_id": id, "content": content, "is_error": isError})
	return b
}

// ---- the adapter ----

type anthropicAdapter struct{}

func (anthropicAdapter) start(p startParams) conversation {
	effort := p.effort
	if effort == "" {
		effort = "medium"
	}
	c := &anthropicConversation{p: p, body: anthropicRequest{
		Model:        p.model,
		MaxTokens:    anthropicMaxTokens,
		OutputConfig: map[string]any{"effort": effort},
		Fallbacks:    "default",
		CacheControl: anthropicEphemeral,
	}}
	if p.system != "" {
		c.body.System = []anthropicText{{Type: "text", Text: p.system, CacheControl: anthropicEphemeral}}
	}
	for _, t := range p.tools {
		c.body.Tools = append(c.body.Tools, anthropicTool{Name: t.name, Description: t.description, InputSchema: t.schema})
	}
	for _, m := range p.history {
		if m.Content == "" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		c.body.Messages = append(c.body.Messages, anthropicMessage{Role: role, Content: []json.RawMessage{textBlock(m.Content)}})
	}
	c.body.Messages = append(c.body.Messages, anthropicMessage{Role: "user", Content: []json.RawMessage{textBlock(p.prompt)}})
	return c
}

func (anthropicAdapter) resume(p startParams, state json.RawMessage) (conversation, error) {
	c := &anthropicConversation{p: p}
	if err := json.Unmarshal(state, &c.body); err != nil {
		return nil, err
	}
	c.body.Model = p.model
	return c, nil
}

func (c *anthropicConversation) state() (json.RawMessage, error) { return json.Marshal(c.body) }

type anthropicConversation struct {
	p    startParams
	body anthropicRequest
}

func (c *anthropicConversation) finalTurn() {
	if len(c.body.Tools) > 0 {
		c.body.ToolChoice = map[string]any{"type": "none"}
	}
	text, _ := json.Marshal(map[string]string{"type": "text", "text": finalTurnPrompt})
	// The prompt joins the user turn holding the tool results: two user
	// turns in a row are not allowed.
	if n := len(c.body.Messages); n > 0 && c.body.Messages[n-1].Role == "user" {
		c.body.Messages[n-1].Content = append(c.body.Messages[n-1].Content, text)
		return
	}
	c.body.Messages = append(c.body.Messages, anthropicMessage{Role: "user", Content: []json.RawMessage{text}})
}

func (c *anthropicConversation) turn(ctx context.Context) (turn, error) {
	resp, err := c.post(ctx)
	if err != nil {
		return turn{}, err
	}
	if resp.StopReason == "refusal" {
		return turn{}, providerError(CodeRefused, "anthropic: stop_reason refusal")
	}
	c.body.Messages = append(c.body.Messages, anthropicMessage{Role: "assistant", Content: resp.Content})

	t := turn{usage: usage{
		input:  resp.Usage.InputTokens + resp.Usage.CacheWritten + resp.Usage.CacheRead,
		output: resp.Usage.OutputTokens,
		cached: resp.Usage.CacheRead,
	}}
	var text strings.Builder
	for _, raw := range resp.Content {
		var b anthropicBlock
		if err := json.Unmarshal(raw, &b); err != nil {
			continue
		}
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			var args map[string]any
			_ = json.Unmarshal(b.Input, &args)
			t.toolCalls = append(t.toolCalls, toolCall{id: b.ID, name: b.Name, args: args})
		}
	}
	t.text = text.String()
	if resp.StopReason != "tool_use" {
		t.toolCalls = nil // a final answer, whatever else it contains
	}
	return t, nil
}

// addResults sends all of a turn's tool results back in one user message.
func (c *anthropicConversation) addResults(results []toolResult) {
	blocks := make([]json.RawMessage, 0, len(results))
	for _, r := range results {
		blocks = append(blocks, toolResultBlock(r.call.id, r.content, r.isError))
	}
	c.body.Messages = append(c.body.Messages, anthropicMessage{Role: "user", Content: blocks})
}

// testKey lists the models: free, and refused with 401 for a bad key.
func (anthropicAdapter) testKey(ctx context.Context, baseURL, key string) error {
	if baseURL == "" {
		baseURL = anthropicBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("Anthropic-Version", anthropicVersion)
	resp, err := anthropicHTTP.Do(req)
	if err != nil {
		return providerError(CodeProvider, "anthropic: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, anthropicMaxBody))
	if resp.StatusCode != http.StatusOK {
		return anthropicError(resp.StatusCode, raw)
	}
	return nil
}

// post sends one Messages request, retrying once on an overloaded or failing
// server. Only the conversation's key is sent — never another credential.
func (c *anthropicConversation) post(ctx context.Context) (anthropicResponse, error) {
	payload, err := json.Marshal(c.body)
	if err != nil {
		return anthropicResponse{}, err
	}
	base := c.p.baseURL
	if base == "" {
		base = anthropicBaseURL
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/v1/messages", bytes.NewReader(payload))
		if err != nil {
			return anthropicResponse{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", c.p.key)
		req.Header.Set("Anthropic-Version", anthropicVersion)
		req.Header.Set("Anthropic-Beta", anthropicFallbackBeta)
		resp, err := anthropicHTTP.Do(req)
		if err != nil {
			return anthropicResponse{}, providerError(CodeProvider, "anthropic: %v", err)
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, anthropicMaxBody))
		resp.Body.Close()
		if err != nil {
			return anthropicResponse{}, providerError(CodeProvider, "anthropic: %v", err)
		}
		if resp.StatusCode == http.StatusOK {
			var out anthropicResponse
			if err := json.Unmarshal(raw, &out); err != nil {
				return anthropicResponse{}, providerError(CodeProvider, "anthropic: bad response: %v", err)
			}
			return out, nil
		}
		if resp.StatusCode >= 500 && attempt == 0 {
			select {
			case <-ctx.Done():
				return anthropicResponse{}, ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		return anthropicResponse{}, anthropicError(resp.StatusCode, raw)
	}
}

// anthropicError maps a non-200 answer onto the shared codes.
func anthropicError(status int, raw []byte) error {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := string(raw)
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Type + ": " + e.Error.Message
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	switch {
	case status == http.StatusUnauthorized || e.Error.Type == "authentication_error":
		return providerError(CodeInvalidKey, "anthropic: %s", msg)
	case status == http.StatusForbidden || status == http.StatusNotFound:
		return providerError(CodeNoModelAccess, "anthropic: %s", msg)
	case status == http.StatusPaymentRequired || strings.Contains(strings.ToLower(msg), "credit balance"):
		return providerError(CodeSpendingLimit, "anthropic: %s", msg)
	case status == http.StatusTooManyRequests:
		return providerError(CodeRateLimited, "anthropic: %s", msg)
	default:
		return overloadedError(status, "anthropic: status %d: %s", status, msg)
	}
}
