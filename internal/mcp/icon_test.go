package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/access"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

// The server icon is announced in the initialize response, so a client such
// as claude.ai can show it next to the connector without fetching anything.
func TestInitializeAnnouncesIcon(t *testing.T) {
	cases := []struct {
		name string
		icon []byte
		want bool
	}{
		{"with icon", []byte("\x89PNG"), true},
		{"without icon", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewServer(&config.Config{}, sparql.New(sparql.QueryInput{}), nil,
				func() access.Authorizer { return access.AllowAll{} }, tc.icon)
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
				`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			body := rec.Body.String()
			if !strings.Contains(body, `"serverInfo"`) {
				t.Fatalf("no initialize result: %d %s", rec.Code, body)
			}
			got := strings.Contains(body, `"src":"data:image/png;base64,iVBORw=="`)
			if got != tc.want {
				t.Fatalf("icon announced = %v, want %v: %s", got, tc.want, body)
			}
		})
	}
}
