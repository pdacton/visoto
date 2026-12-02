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

// The OpenAI-compatible adapter: Chat Completions with tool calls. Serves
// Mistral, Infomaniak (Apertus), self-hosted servers such as vLLM, and
// Gemini's OpenAI-compatible endpoint — anything speaking this wire format;
// base_url tells them apart. OpenAI's own models use the Responses adapter
// (openai_responses.go): here they refuse tools while reasoning.

const (
	openaiTimeout = 120 * time.Second
	openaiMaxBody = 8 << 20
)

var openaiHTTP = &http.Client{Timeout: openaiTimeout}

type openaiAdapter struct{}

type openaiTool struct {
	Type     string         `json:"type"`
	Function openaiFunction `json:"function"`
}

type openaiFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type openaiRequest struct {
	Model    string            `json:"model"`
	Messages []json.RawMessage `json:"messages"`
	Tools    []openaiTool      `json:"tools,omitempty"`
	// ToolChoice is "none" on the final turn, else unset (auto).
	ToolChoice string `json:"tool_choice,omitempty"`
}

type openaiResponse struct {
	Choices []struct {
		Message      json.RawMessage `json:"message"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// openaiMessage is the part of an assistant message the adapter reads; the
// message itself goes back as received (raw), because providers hang data
// off it that the next call needs — Gemini's thought signatures in
// tool_calls[].extra_content, for one (architecture §10, V3).
type openaiMessage struct {
	Content   json.RawMessage `json:"content"`
	ToolCalls []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

func openaiMsg(role, content string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"role": role, "content": content})
	return b
}

func (openaiAdapter) start(p startParams) conversation {
	c := &openaiConversation{p: p, body: openaiRequest{Model: p.model}}
	if p.system != "" {
		c.body.Messages = append(c.body.Messages, openaiMsg("system", p.system))
	}
	for _, m := range p.history {
		if m.Content == "" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		c.body.Messages = append(c.body.Messages, openaiMsg(role, m.Content))
	}
	c.body.Messages = append(c.body.Messages, openaiMsg("user", p.prompt))
	for _, t := range p.tools {
		c.body.Tools = append(c.body.Tools, openaiTool{Type: "function", Function: openaiFunction{Name: t.name, Description: t.description, Parameters: t.schema}})
	}
	return c
}

type openaiConversation struct {
	p     startParams
	body  openaiRequest
	final bool // the final turn: no tool calls, so no leak guard either
}

func (c *openaiConversation) finalTurn() {
	c.final = true
	if len(c.body.Tools) > 0 {
		c.body.ToolChoice = "none"
	}
	c.body.Messages = append(c.body.Messages, openaiMsg("user", finalTurnPrompt))
}

func (c *openaiConversation) state() (json.RawMessage, error) { return json.Marshal(c.body) }

func (openaiAdapter) resume(p startParams, state json.RawMessage) (conversation, error) {
	c := &openaiConversation{p: p}
	if err := json.Unmarshal(state, &c.body); err != nil {
		return nil, err
	}
	c.body.Model = p.model
	return c, nil
}

func (c *openaiConversation) turn(ctx context.Context) (turn, error) {
	return c.guardedTurn(ctx)
}

func (c *openaiConversation) once(ctx context.Context) (turn, error) {
	payload, err := json.Marshal(c.body)
	if err != nil {
		return turn{}, err
	}
	raw, err := openaiDo(ctx, http.MethodPost, c.p.baseURL, "/chat/completions", c.p.key, payload)
	if err != nil {
		return turn{}, err
	}
	var resp openaiResponse
	if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Choices) == 0 {
		return turn{}, providerError(CodeProvider, "openai: bad response: %.300s", raw)
	}
	choice := resp.Choices[0]
	if choice.FinishReason == "content_filter" {
		return turn{}, providerError(CodeRefused, "openai: finish_reason content_filter")
	}
	var msg openaiMessage
	if err := json.Unmarshal(choice.Message, &msg); err != nil {
		return turn{}, providerError(CodeProvider, "openai: bad message: %v", err)
	}
	c.body.Messages = append(c.body.Messages, choice.Message)

	t := turn{usage: usage{input: resp.Usage.PromptTokens, output: resp.Usage.CompletionTokens}}
	var text string
	if json.Unmarshal(msg.Content, &text) == nil {
		t.text = text
	}
	for _, tc := range msg.ToolCalls {
		var args map[string]any
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		t.toolCalls = append(t.toolCalls, toolCall{id: tc.ID, name: tc.Function.Name, args: args})
	}
	return t, nil
}

func (c *openaiConversation) addResults(results []toolResult) {
	for _, r := range results {
		content := r.content
		if r.isError {
			content = "Error: " + content
		}
		b, _ := json.Marshal(map[string]string{"role": "tool", "tool_call_id": r.call.id, "content": content})
		c.body.Messages = append(c.body.Messages, b)
	}
}

// testKey lists the models: free, and refused with 401 for a bad key (V5).
func (openaiAdapter) testKey(ctx context.Context, baseURL, key string) error {
	_, err := openaiDo(ctx, http.MethodGet, baseURL, "/models", key, nil)
	return err
}

// openaiDo sends one request with the bearer key, retrying once on a
// failing server, and maps a non-200 answer onto the shared codes.
func openaiDo(ctx context.Context, method, baseURL, path, key string, payload []byte) ([]byte, error) {
	if baseURL == "" {
		return nil, providerError(CodeProvider, "openai: no base_url")
	}
	url := strings.TrimRight(baseURL, "/") + path
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, body)
		if err != nil {
			return nil, err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := openaiHTTP.Do(req)
		if err != nil {
			return nil, providerError(CodeProvider, "openai: %v", err)
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, openaiMaxBody))
		resp.Body.Close()
		if err != nil {
			return nil, providerError(CodeProvider, "openai: %v", err)
		}
		if resp.StatusCode == http.StatusOK {
			return raw, nil
		}
		if resp.StatusCode >= 500 && attempt == 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		return nil, openaiError(resp.StatusCode, raw)
	}
}

// openaiError maps a non-200 answer onto the shared codes. Providers differ
// in detail; the status and OpenAI's error codes cover the common cases.
func openaiError(status int, raw []byte) error {
	var e struct {
		Error struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	msg := string(raw)
	if len(msg) > 300 {
		msg = msg[:300]
	}
	code, _ := e.Error.Code.(string)
	switch {
	case status == http.StatusUnauthorized || code == "invalid_api_key":
		return providerError(CodeInvalidKey, "openai: %s", msg)
	case status == http.StatusPaymentRequired || code == "insufficient_quota" || e.Error.Type == "insufficient_quota":
		return providerError(CodeSpendingLimit, "openai: %s", msg)
	case status == http.StatusTooManyRequests:
		return providerError(CodeRateLimited, "openai: %s", msg)
	case status == http.StatusForbidden || status == http.StatusNotFound || code == "model_not_found":
		return providerError(CodeNoModelAccess, "openai: %s", msg)
	default:
		return overloadedError(status, "openai: status %d: %s", status, msg)
	}
}
