package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/i18n"
	"github.com/pdacton/visoto/internal/lang"
	"github.com/pdacton/visoto/internal/templates"
)

// A running debug server picks up edited and new templates with their async
// queries, reports a broken one, and recovers once it is fixed.
func TestTemplateReloader(t *testing.T) {
	t.Chdir("..") // InitPartials reads templates/partials/… relative to the repository root.
	gin.SetMode(gin.TestMode)

	savedLangs, savedCatalogs, savedIdx := siteLangs, catalogs, currentAsyncIndex()
	t.Cleanup(func() {
		siteLangs, catalogs = savedLangs, savedCatalogs
		savedIdx.install()
	})
	siteLangs = lang.New(configLanguages(config.DefaultLanguages()), "en")
	var err error
	if catalogs, err = i18n.Load("locales", siteLangs.Codes()); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	write := func(page, body string) {
		t.Helper()
		mustWrite(t, filepath.Join(dir, "pages", page), `{{ define "content" }}`+body+`{{ end }}`)
	}
	mustWrite(t, filepath.Join(dir, "layout", "base.html"), `<html>{{ template "content" . }}</html>`)
	write("a.html", "first")

	reloader := newTemplateReloader(dir)
	reloader.serve(templates.Load(dir, catalogs, siteLangs))
	router := gin.New()
	router.Use(reloader.middleware())
	router.HTMLRender = reloader
	router.GET("/:page", func(c *gin.Context) {
		c.HTML(http.StatusOK, templates.Name("en", "pages/"+c.Param("page")), nil)
	})
	expect := func(page string, status int, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+page, nil))
		if w.Code != status || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("GET /%s = %d %q, want %d containing %q", page, w.Code, w.Body.String(), status, want)
		}
	}

	expect("a.html", http.StatusOK, "first")

	write("a.html", "edited page")
	expect("a.html", http.StatusOK, "edited page")

	write("b.html", `new page<sparql-async id="q">SELECT ?s WHERE { ?s a ex:C }</sparql-async>`)
	expect("b.html", http.StatusOK, "new page")
	if _, ok := findAsyncQuery("pages/b.html", "q"); !ok {
		t.Error("the new template's async query is not indexed")
	}

	write("a.html", "broken {{ if }}")
	expect("a.html", http.StatusInternalServerError, "a.html")
	expect("a.html", http.StatusInternalServerError, "a.html") // still, without another change

	write("a.html", "fixed again")
	expect("a.html", http.StatusOK, "fixed again")
}
