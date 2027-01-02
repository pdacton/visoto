package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/client"
	goMcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/pdacton/visoto/internal/access"
)

// Server is the Visoto MCP server: served over HTTP at /mcp for outside
// clients, and called in-process by the chat (architecture §5).
type Server struct {
	mux http.Handler
	mcp *server.MCPServer

	once   sync.Once
	client *client.Client
	err    error
}

// ServeHTTP serves /mcp, /mcp/signin and /health.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

const chatToolTimeout = 60 * time.Second

// inProcess is the one in-process client, started on first use.
func (s *Server) inProcess() (*client.Client, error) {
	s.once.Do(func() {
		c, err := client.NewInProcessClient(s.mcp)
		if err == nil {
			err = c.Start(context.Background())
		}
		if err == nil {
			_, err = c.Initialize(context.Background(), goMcp.InitializeRequest{
				Params: goMcp.InitializeParams{ClientInfo: goMcp.Implementation{Name: "visoto-chat", Version: "1.0"}},
			})
		}
		s.client, s.err = c, err
	})
	return s.client, s.err
}

// ChatTools lists the tools as the chat offers them to a model.
func (s *Server) ChatTools(ctx context.Context) ([]goMcp.Tool, error) {
	c, err := s.inProcess()
	if err != nil {
		return nil, err
	}
	res, err := c.ListTools(ctx, goMcp.ListToolsRequest{})
	if err != nil {
		return nil, err
	}
	return res.Tools, nil
}

// ChatCall runs one tool for the chat with the caller's context, so the
// Authorizer sees the caller's identity (AG-25). The context is marked as
// sending results to an outside AI (AG-27), and visoto_link values come out
// relative — the chat renders them on Visoto's own pages (AG-45). A failure
// comes back as an error result the model sees, never as a Go error.
func (s *Server) ChatCall(ctx context.Context, name string, args map[string]any) (string, bool) {
	c, err := s.inProcess()
	if err != nil {
		return fmt.Sprintf("MCP unavailable: %v", err), true
	}
	ctx, cancel := context.WithTimeout(ctx, chatToolTimeout)
	defer cancel()
	ctx = access.WithExternalAI(withCompact(contextWithBaseURL(ctx, "")))
	res, err := c.CallTool(ctx, goMcp.CallToolRequest{Params: goMcp.CallToolParams{Name: name, Arguments: args}})
	if err != nil {
		return fmt.Sprintf("MCP tool call failed: %v", err), true
	}
	var sb strings.Builder
	for _, part := range res.Content {
		if text, ok := part.(goMcp.TextContent); ok {
			sb.WriteString(text.Text)
		}
	}
	if sb.Len() == 0 {
		return "(no result)", res.IsError
	}
	return sb.String(), res.IsError
}
