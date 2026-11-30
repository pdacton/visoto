package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTestHostGuardsPluginRoutes(t *testing.T) {
	savedCfg, savedAuthz := cfg, authz
	t.Cleanup(func() { cfg, authz = savedCfg, savedAuthz })
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := TestHost(router, "", t.TempDir(), Store{Slug: "public"}, Store{Slug: "private"})
	if err := (testPlugin{}).Init(h); err != nil {
		t.Fatal(err)
	}
	h.Handle(http.MethodGet, "/data", ActionBrowse, func(c *gin.Context) { c.String(http.StatusOK, "data") })

	if rec := serveAs(router, "GET", "/data?endpoint=private", ""); rec.Code != http.StatusForbidden {
		t.Errorf("anonymous private: %d, want 403", rec.Code)
	}
	if rec := serveAs(router, "GET", "/data?endpoint=private", "u"); rec.Code != http.StatusOK {
		t.Errorf("signed-in private: %d, want 200", rec.Code)
	}
	if rec := serveAs(router, "GET", authCheckPath, "", "X-Forwarded-Uri", "/data?endpoint=private"); rec.Code != http.StatusForbidden {
		t.Errorf("auth check anonymous private: %d, want 403", rec.Code)
	}
}

// redirectDenier refuses like testAuthorizer and answers with a redirect.
type redirectDenier struct{ testAuthorizer }

func (redirectDenier) Deny(c *gin.Context, _ Access) {
	http.SetCookie(c.Writer, &http.Cookie{Name: "selectedEndpoint", Path: "/", MaxAge: -1})
	c.Redirect(http.StatusSeeOther, "/elsewhere")
}

type redirectPlugin struct{}

func (redirectPlugin) Init(h *Host) error {
	if err := (testPlugin{}).Init(h); err != nil {
		return err
	}
	h.SetAuthorizer(redirectDenier{})
	return nil
}

// The forward_auth check hands Caddy the refusal the real request would get,
// headers and all, not a bare 403.
func TestAuthCheckPassesTheDenierResponse(t *testing.T) {
	router := gin.New()
	h := TestHost(router, "", t.TempDir(), Store{Slug: "public"}, Store{Slug: "private"})
	if err := (redirectPlugin{}).Init(h); err != nil {
		t.Fatal(err)
	}
	h.Handle(http.MethodGet, "/data", ActionBrowse, func(c *gin.Context) { c.String(http.StatusOK, "data") })

	rec := serveAs(router, "GET", authCheckPath, "", "X-Forwarded-Uri", "/data?endpoint=private")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/elsewhere" {
		t.Errorf("refused check: %d %q, want 303 /elsewhere", rec.Code, rec.Header().Get("Location"))
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "selectedEndpoint=") {
		t.Errorf("refused check dropped Set-Cookie: %q", rec.Header().Get("Set-Cookie"))
	}
	if rec := serveAs(router, "GET", authCheckPath, "u", "X-Forwarded-Uri", "/data?endpoint=private"); rec.Code != http.StatusNoContent {
		t.Errorf("allowed check: %d, want 204", rec.Code)
	}
}
