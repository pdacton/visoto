package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Tool calls a model writes into its reply text instead of making them.
//
// Apertus (on Infomaniak's vLLM) does this in about one reply in three: its
// native "<|tools_prefix|>[…]" block that the server failed to parse, an
// XML-like <invoke> block, a "run_sparql_query(…)" line, or an announcement
// ("Ich rufe run_sparql_query auf…") and a stop. Unhandled, that text reaches
// the user as the answer while nothing runs.
//
// guardedTurn first parses a leaked call it recognizes and runs it as if the
// model had made it. Otherwise, when the text still looks like a call or an
// announcement, it asks the model once more with a nudge. An announcement only
// counts before the first tool result: a final answer may name the tool it
// used. Other models never trigger either path.

const leakedToolCallNudge = "Your reply described or wrote out a tool call, but no tool ran. " +
	"Make the call now through the function-calling interface, not in your reply text."

func (c *openaiConversation) guardedTurn(ctx context.Context) (turn, error) {
	afterResults := c.lastRole() == "tool"
	t, err := c.once(ctx)
	if err != nil || len(t.toolCalls) > 0 || c.final || c.recoverLeaked(&t) {
		return t, err
	}
	if !leakedToolCall(t.text, c.p.tools) && (afterResults || !mentionsTool(t.text, c.p.tools)) {
		return t, nil
	}
	c.body.Messages = append(c.body.Messages, openaiMsg("user", leakedToolCallNudge))
	retry, err := c.once(ctx)
	if err == nil && len(retry.toolCalls) == 0 {
		c.recoverLeaked(&retry)
	}
	retry.usage.add(t.usage)
	return retry, err
}

// recoverLeaked turns tool calls written into t.text into real ones. The
// stored assistant message is rewritten to carry them, so the tool results
// that follow answer a call the provider can see.
func (c *openaiConversation) recoverLeaked(t *turn) bool {
	calls, prose := parseLeakedCalls(t.text, c.p.tools)
	if len(calls) == 0 {
		return false
	}
	type fn struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	type call struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function fn     `json:"function"`
	}
	msg := struct {
		Role      string  `json:"role"`
		Content   *string `json:"content"`
		ToolCalls []call  `json:"tool_calls"`
	}{Role: "assistant"}
	if prose != "" {
		msg.Content = &prose
	}
	for _, tc := range calls {
		args, _ := json.Marshal(tc.args)
		msg.ToolCalls = append(msg.ToolCalls, call{ID: tc.id, Type: "function", Function: fn{Name: tc.name, Arguments: string(args)}})
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	c.body.Messages[len(c.body.Messages)-1] = raw
	t.text, t.toolCalls = prose, calls
	return true
}

// lastRole is the role of the newest message in the conversation.
func (c *openaiConversation) lastRole() string {
	if len(c.body.Messages) == 0 {
		return ""
	}
	var m struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(c.body.Messages[len(c.body.Messages)-1], &m)
	return m.Role
}

const toolsPrefix, toolsSuffix = "<|tools_prefix|>", "<|tools_suffix|>"

var (
	invokePattern    = regexp.MustCompile(`(?s)<invoke\s+name="([^"]+)"\s*>(.*?)</invoke>`)
	paramPattern     = regexp.MustCompile(`(?s)<param(?:eter)?\s+name="([^"]+)"\s*>(.*?)</param(?:eter)?>`)
	childPattern     = regexp.MustCompile(`(?s)<([A-Za-z_][\w-]*)>(.*?)</([A-Za-z_][\w-]*)>`)
	parametersTagsRe = regexp.MustCompile(`</?parameters>`)
	jsonCallPattern  = regexp.MustCompile(`\{\s*"name"\s*:\s*"`)
)

// parseLeakedCalls extracts the calls of known tools from text, in Apertus's
// native block or <invoke> blocks, and returns the prose before them.
func parseLeakedCalls(text string, tools []toolDecl) ([]toolCall, string) {
	if len(tools) == 0 {
		return nil, ""
	}
	byName := make(map[string]toolDecl, len(tools))
	for _, t := range tools {
		byName[t.name] = t
	}
	var calls []toolCall
	add := func(name string, args map[string]any) {
		if _, ok := byName[name]; ok {
			if args == nil {
				args = map[string]any{}
			}
			for k, v := range args {
				if v == nil {
					delete(args, k)
				}
			}
			calls = append(calls, toolCall{id: fmt.Sprintf("leaked-%d", len(calls)+1), name: name, args: args})
		}
	}
	cut := len(text)

	if i := strings.Index(text, toolsPrefix); i >= 0 {
		cut = i
		block, _, _ := strings.Cut(text[i+len(toolsPrefix):], toolsSuffix)
		var items []map[string]json.RawMessage
		if json.NewDecoder(strings.NewReader(block)).Decode(&items) == nil {
			for _, item := range items {
				// {"tool": {args}} (Apertus) or {"name": "tool", "arguments": {args}}.
				var name string
				if json.Unmarshal(item["name"], &name) == nil && name != "" {
					var args map[string]any
					_ = json.Unmarshal(item["arguments"], &args)
					add(name, args)
					continue
				}
				for name, raw := range item {
					var args map[string]any
					_ = json.Unmarshal(raw, &args)
					add(name, args)
				}
			}
		}
	}

	for _, m := range invokePattern.FindAllStringSubmatchIndex(text, -1) {
		cut = min(cut, m[0])
		name, body := text[m[2]:m[3]], parametersTagsRe.ReplaceAllString(text[m[4]:m[5]], "")
		tool, ok := byName[name]
		if !ok {
			continue
		}
		args := map[string]any{}
		for _, p := range paramPattern.FindAllStringSubmatch(body, -1) {
			args[p[1]] = typedArg(tool, p[1], p[2])
		}
		if len(args) == 0 {
			for _, p := range childPattern.FindAllStringSubmatch(body, -1) {
				if p[1] == p[3] {
					args[p[1]] = typedArg(tool, p[1], p[2])
				}
			}
		}
		add(name, args)
	}
	if len(calls) == 0 {
		// {"name": "tool", "arguments": {…}} objects, fenced or bare.
		for _, m := range jsonCallPattern.FindAllStringIndex(text, -1) {
			var obj struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.NewDecoder(strings.NewReader(text[m[0]:])).Decode(&obj) != nil {
				continue
			}
			var args map[string]any
			if json.Unmarshal(obj.Arguments, &args) != nil {
				var s string // some models send the arguments as a JSON string
				if json.Unmarshal(obj.Arguments, &s) == nil {
					_ = json.Unmarshal([]byte(s), &args)
				}
			}
			if _, ok := byName[obj.Name]; ok {
				cut = min(cut, m[0])
				add(obj.Name, args)
			}
		}
	}
	if len(calls) == 0 {
		return nil, ""
	}
	prose := strings.TrimSpace(text[:cut])
	prose = strings.TrimSpace(strings.TrimSuffix(prose, "```json"))
	return calls, strings.TrimSpace(strings.TrimSuffix(prose, "```"))
}

// typedArg converts a text value to the type the tool's schema declares, so a
// limit arrives as a number, not "50".
func typedArg(tool toolDecl, name, value string) any {
	value = strings.TrimSpace(value)
	props, _ := tool.schema["properties"].(map[string]any)
	prop, _ := props[name].(map[string]any)
	switch prop["type"] {
	case "integer":
		if n, err := strconv.Atoi(value); err == nil {
			return n
		}
	case "number":
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	case "boolean":
		if b, err := strconv.ParseBool(value); err == nil {
			return b
		}
	}
	return value
}

// leakedToolCall reports whether text looks like a tool call written out as
// text: a tag such as <invoke>, or a known tool name followed by "(" or
// quoted as a "name" value.
func leakedToolCall(text string, tools []toolDecl) bool {
	if len(tools) == 0 || text == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, tag := range []string{"<invoke", "<tool_call", "<function_call", "<function=", "<|tools_prefix|>"} {
		if strings.Contains(lower, tag) {
			return true
		}
	}
	for _, t := range tools {
		if leakedCallPattern(t.name).MatchString(text) {
			return true
		}
	}
	return false
}

func leakedCallPattern(name string) *regexp.Regexp {
	q := regexp.QuoteMeta(name)
	return regexp.MustCompile(`\b` + q + `\s*\(|"name"\s*:\s*"` + q + `"`)
}

// mentionsTool reports whether text names one of the tools.
func mentionsTool(text string, tools []toolDecl) bool {
	for _, t := range tools {
		if strings.Contains(text, t.name) {
			return true
		}
	}
	return false
}
