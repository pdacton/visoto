package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The Gemini adapter: Gemini's native generateContent API. Kept until Gemini
// runs on the OpenAI-compatible adapter (Q6, roadmap R2).

const (
	geminiTimeout = 30 * time.Second
	geminiMaxBody = 8 << 20
)

// geminiBaseURL is the public API root; a provider base_url overrides it and
// tests point it at a fake.
var geminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"

var geminiHTTP = &http.Client{Timeout: geminiTimeout}

type geminiAdapter struct{}

func (geminiAdapter) start(p startParams) conversation {
	c := &geminiConversation{p: p}
	// The system prompt goes in as the first user turn with a model
	// acknowledgment — how this chat has always prompted Gemini.
	c.contents = append(c.contents,
		geminiContent{Role: "user", Parts: []geminiPart{{Text: p.system}}},
		geminiContent{Role: "model", Parts: []geminiPart{{Text: "I understand. I will answer questions based on the provided SPARQL data and use the available tools to fetch additional information when needed."}}},
	)
	for _, m := range p.history {
		if m.Content == "" {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		c.contents = append(c.contents, geminiContent{Role: role, Parts: []geminiPart{{Text: m.Content}}})
	}
	c.contents = append(c.contents, geminiContent{Role: "user", Parts: []geminiPart{{Text: p.prompt}}})
	if len(p.tools) > 0 {
		decls := make([]geminiFunctionDecl, 0, len(p.tools))
		for _, t := range p.tools {
			decls = append(decls, geminiFunctionDecl{Name: t.name, Description: t.description, Parameters: geminiSchema(t.schema)})
		}
		c.tools = []geminiTool{{FunctionDeclarations: decls}}
	}
	return c
}

// geminiSchemaKeys are the JSON Schema keywords Gemini's native API accepts;
// it answers 400 on others (e.g. "default", "additionalProperties").
var geminiSchemaKeys = map[string]bool{
	"type": true, "description": true, "enum": true, "format": true, "nullable": true,
	"properties": true, "required": true, "items": true,
	"minimum": true, "maximum": true, "minItems": true, "maxItems": true,
}

// geminiSchema keeps only what Gemini accepts, recursively.
func geminiSchema(s map[string]any) map[string]any {
	out := make(map[string]any, len(s))
	for k, v := range s {
		if !geminiSchemaKeys[k] {
			continue
		}
		switch k {
		case "properties":
			if props, ok := v.(map[string]any); ok {
				clean := make(map[string]any, len(props))
				for name, p := range props {
					if pm, ok := p.(map[string]any); ok {
						clean[name] = geminiSchema(pm)
					}
				}
				v = clean
			}
		case "items":
			if im, ok := v.(map[string]any); ok {
				v = geminiSchema(im)
			}
		}
		out[k] = v
	}
	return out
}

type geminiConversation struct {
	p        startParams
	contents []geminiContent
	tools    []geminiTool
	final    bool
}

func (c *geminiConversation) finalTurn() {
	c.final = true
	part := geminiPart{Text: finalTurnPrompt}
	// The prompt joins the user turn holding the function responses.
	if n := len(c.contents); n > 0 && c.contents[n-1].Role == "user" {
		c.contents[n-1].Parts = append(c.contents[n-1].Parts, part)
		return
	}
	c.contents = append(c.contents, geminiContent{Role: "user", Parts: []geminiPart{part}})
}

type geminiState struct {
	Contents []geminiContent `json:"contents"`
	Tools    []geminiTool    `json:"tools,omitempty"`
}

func (c *geminiConversation) state() (json.RawMessage, error) {
	return json.Marshal(geminiState{Contents: c.contents, Tools: c.tools})
}

func (geminiAdapter) resume(p startParams, state json.RawMessage) (conversation, error) {
	var st geminiState
	if err := json.Unmarshal(state, &st); err != nil {
		return nil, err
	}
	return &geminiConversation{p: p, contents: st.Contents, tools: st.Tools}, nil
}

func (c *geminiConversation) turn(ctx context.Context) (turn, error) {
	body := geminiRequest{Contents: c.contents, Tools: c.tools}
	if len(c.tools) > 0 {
		mode := "AUTO"
		if c.final {
			mode = "NONE"
		}
		body.ToolConfig = &geminiToolConfig{FunctionCallingConfig: geminiFunctionCallingConfig{Mode: mode}}
	}
	resp, err := c.post(ctx, body)
	if err != nil {
		return turn{}, err
	}
	if len(resp.Candidates) == 0 {
		return turn{}, providerError(CodeProvider, "gemini: no candidates in response")
	}
	cand := resp.Candidates[0].Content
	// The model turn goes back exactly as it came: its parts carry thought
	// signatures Gemini requires on the next call.
	c.contents = append(c.contents, cand)

	t := turn{usage: usage{
		input:  resp.UsageMetadata.PromptTokenCount,
		output: resp.UsageMetadata.CandidatesTokenCount + resp.UsageMetadata.ThoughtsTokenCount,
	}}
	var text strings.Builder
	for _, part := range cand.Parts {
		switch {
		case part.FunctionCall != nil:
			t.toolCalls = append(t.toolCalls, toolCall{name: part.FunctionCall.Name, args: part.FunctionCall.Args})
		case !part.Thought && part.Text != "":
			text.WriteString(part.Text)
		}
	}
	t.text = text.String()
	return t, nil
}

func (c *geminiConversation) addResults(results []toolResult) {
	parts := make([]geminiPart, 0, len(results))
	for _, r := range results {
		parts = append(parts, geminiPart{FunctionResponse: &geminiFunctionResponse{
			Name:     r.call.name,
			Response: map[string]any{"result": r.content, "isError": r.isError},
		}})
	}
	c.contents = append(c.contents, geminiContent{Role: "user", Parts: parts})
}

func (c *geminiConversation) post(ctx context.Context, body geminiRequest) (geminiResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return geminiResponse{}, err
	}
	base := c.p.baseURL
	if base == "" {
		base = geminiBaseURL
	}
	url := strings.TrimRight(base, "/") + "/models/" + c.p.model + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return geminiResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", c.p.key) // a header, so the key never sits in a URL
	resp, err := geminiHTTP.Do(req)
	if err != nil {
		return geminiResponse{}, providerError(CodeProvider, "gemini: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, geminiMaxBody))
	if err != nil {
		return geminiResponse{}, providerError(CodeProvider, "gemini: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		return geminiResponse{}, geminiError(resp.StatusCode, raw)
	}
	var out geminiResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return geminiResponse{}, providerError(CodeProvider, "gemini: bad response: %v", err)
	}
	return out, nil
}

// testKey lists the models: free, and refused for a bad key.
func (geminiAdapter) testKey(ctx context.Context, baseURL, key string) error {
	if baseURL == "" {
		baseURL = geminiBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Goog-Api-Key", key)
	resp, err := geminiHTTP.Do(req)
	if err != nil {
		return providerError(CodeProvider, "gemini: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, geminiMaxBody))
	if resp.StatusCode != http.StatusOK {
		return geminiError(resp.StatusCode, raw)
	}
	return nil
}

var retryDelayPattern = regexp.MustCompile(`"retryDelay"\s*:\s*"([^"]+)"`)

// geminiError maps a non-200 answer onto the shared codes.
func geminiError(status int, raw []byte) error {
	body := string(raw)
	if len(body) > 300 {
		body = body[:300]
	}
	switch {
	case status == http.StatusTooManyRequests:
		e := &Error{Code: CodeRateLimited, Detail: "gemini: " + body}
		if m := retryDelayPattern.FindSubmatch(raw); len(m) == 2 {
			e.RetryAfter = string(m[1])
		}
		return e
	case status == http.StatusUnauthorized || status == http.StatusForbidden ||
		(status == http.StatusBadRequest && strings.Contains(body, "API_KEY_INVALID")):
		return providerError(CodeInvalidKey, "gemini: status %d: %s", status, body)
	case status == http.StatusNotFound:
		return providerError(CodeNoModelAccess, "gemini: status %d: %s", status, body)
	default:
		return overloadedError(status, "gemini: status %d: %s", status, body)
	}
}
