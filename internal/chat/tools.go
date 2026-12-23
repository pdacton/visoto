package chat

import (
	"context"
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
)

// ToolHost runs the Visoto MCP tools for the chat: the MCP server itself,
// called in-process with the caller's context (internal/mcp.Server).
type ToolHost interface {
	ChatTools(ctx context.Context) ([]mcp.Tool, error)
	ChatCall(ctx context.Context, name string, args map[string]any) (content string, isError bool)
}

// toolDecl is one MCP tool as every adapter gets it: a name, a description
// and a JSON Schema for the arguments.
type toolDecl struct {
	name        string
	description string
	schema      map[string]any
}

// toolDecls reads the tier's tools from the MCP server, so their descriptions
// and schemas are the server's — no hand-kept copy to drift. The endpoint
// parameter is left out: the server fills it in (tier.runner).
func toolDecls(ctx context.Context, host ToolHost, t tier) ([]toolDecl, error) {
	tools, err := host.ChatTools(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]toolDecl, 0, len(tools))
	for _, tool := range tools {
		if !t.allows(tool.Name) {
			continue
		}
		raw := tool.RawInputSchema
		if len(raw) == 0 {
			if raw, err = json.Marshal(tool.InputSchema); err != nil {
				return nil, err
			}
		}
		var schema map[string]any
		if err := json.Unmarshal(raw, &schema); err != nil {
			return nil, err
		}
		if schema["type"] == nil {
			schema["type"] = "object"
		}
		if schema["properties"] == nil {
			schema["properties"] = map[string]any{}
		}
		if props, ok := schema["properties"].(map[string]any); ok {
			delete(props, "endpoint")
		}
		out = append(out, toolDecl{name: tool.Name, description: tool.Description, schema: schema})
	}
	return out, nil
}
