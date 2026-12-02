package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// The OpenAI Responses adapter (/v1/responses), for OpenAI's own models.
// Chat Completions refuses tools on a reasoning model ("Function tools with
// reasoning_effort are not supported … use /v1/responses"); Responses runs
// both and hands the reasoning back as encrypted items, so it carries over
// between tool rounds.
//
// Stateless, like every adapter: store is false, nothing stays at OpenAI and
// no previous_response_id is used. The whole item list — reasoning items with
// their encrypted_content included — lives in the conversation state and is
// sent again on each call.

// openaiResponsesBaseURL is the public API root; a provider base_url
// overrides it.
var openaiResponsesBaseURL = "https://api.openai.com/v1"

type openaiResponsesAdapter struct{}

type responsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
	Strict      bool           `json:"strict"`
}

type responsesRequest struct {
	Model        string            `json:"model"`
	Instructions string            `json:"instructions,omitempty"`
	Input        []json.RawMessage `json:"input"`
	Tools        []responsesTool   `json:"tools,omitempty"`
	ToolChoice   string            `json:"tool_choice,omitempty"` // "none" on the final turn
	Store        bool              `json:"store"`
	Include      []string          `json:"include,omitempty"`
}

type responsesResponse struct {
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []json.RawMessage `json:"output"`
	Usage  struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// responsesItem is the part of an output item the adapter reads; the item
// itself goes back as received.
type responsesItem struct {
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
}

func responsesMsg(role, content string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"role": role, "content": content})
	return b
}

func (openaiResponsesAdapter) start(p startParams) conversation {
	c := &responsesConversation{p: p, body: responsesRequest{
		Model:        p.model,
		Instructions: p.system,
		Include:      []string{"reasoning.encrypted_content"},
	}}
	for _, m := range p.history {
		if m.Content == "" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		c.body.Input = append(c.body.Input, responsesMsg(role, m.Content))
	}
	c.body.Input = append(c.body.Input, responsesMsg("user", p.prompt))
	for _, t := range p.tools {
		c.body.Tools = append(c.body.Tools, responsesTool{Type: "function", Name: t.name, Description: t.description, Parameters: t.schema})
	}
	return c
}

func (openaiResponsesAdapter) resume(p startParams, state json.RawMessage) (conversation, error) {
	c := &responsesConversation{p: p}
	if err := json.Unmarshal(state, &c.body); err != nil {
		return nil, err
	}
	c.body.Model = p.model
	return c, nil
}

type responsesConversation struct {
	p    startParams
	body responsesRequest
}

func (c *responsesConversation) finalTurn() {
	if len(c.body.Tools) > 0 {
		c.body.ToolChoice = "none"
	}
	c.body.Input = append(c.body.Input, responsesMsg("user", finalTurnPrompt))
}

func (c *responsesConversation) state() (json.RawMessage, error) { return json.Marshal(c.body) }

func (c *responsesConversation) baseURL() string {
	if c.p.baseURL != "" {
		return c.p.baseURL
	}
	return openaiResponsesBaseURL
}

func (c *responsesConversation) turn(ctx context.Context) (turn, error) {
	c.body.Store = false
	payload, err := json.Marshal(c.body)
	if err != nil {
		return turn{}, err
	}
	raw, err := openaiDo(ctx, http.MethodPost, c.baseURL(), "/responses", c.p.key, payload)
	if err != nil {
		return turn{}, err
	}
	var resp responsesResponse
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Status == "" {
		return turn{}, providerError(CodeProvider, "openai responses: bad response: %.300s", raw)
	}
	if resp.IncompleteDetails != nil && resp.IncompleteDetails.Reason == "content_filter" {
		return turn{}, providerError(CodeRefused, "openai responses: incomplete, content_filter")
	}
	if resp.Status == "failed" {
		return turn{}, providerError(CodeProvider, "openai responses: status failed: %.300s", raw)
	}

	t := turn{usage: usage{input: resp.Usage.InputTokens, output: resp.Usage.OutputTokens}}
	var text []string
	refused := ""
	for _, rawItem := range resp.Output {
		var item responsesItem
		if err := json.Unmarshal(rawItem, &item); err != nil {
			return turn{}, providerError(CodeProvider, "openai responses: bad output item: %v", err)
		}
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				switch part.Type {
				case "output_text":
					text = append(text, part.Text)
				case "refusal":
					refused = part.Refusal
				}
			}
		case "function_call":
			var args map[string]any
			_ = json.Unmarshal([]byte(item.Arguments), &args)
			t.toolCalls = append(t.toolCalls, toolCall{id: item.CallID, name: item.Name, args: args})
		}
		// Every item — reasoning included — goes back on the next call.
		c.body.Input = append(c.body.Input, rawItem)
	}
	if refused != "" && len(text) == 0 && len(t.toolCalls) == 0 {
		return turn{}, providerError(CodeRefused, "openai responses: refusal: %.300s", refused)
	}
	t.text = strings.Join(text, "\n\n")
	return t, nil
}

func (c *responsesConversation) addResults(results []toolResult) {
	for _, r := range results {
		content := r.content
		if r.isError {
			content = "Error: " + content
		}
		b, _ := json.Marshal(map[string]string{"type": "function_call_output", "call_id": r.call.id, "output": content})
		c.body.Input = append(c.body.Input, b)
	}
}

// testKey lists the models: free, and refused with 401 for a bad key (V5).
func (openaiResponsesAdapter) testKey(ctx context.Context, baseURL, key string) error {
	if baseURL == "" {
		baseURL = openaiResponsesBaseURL
	}
	_, err := openaiDo(ctx, http.MethodGet, baseURL, "/models", key, nil)
	return err
}
