package app

// Template reloading for debug mode.
//
// Release mode parses every template once at startup. While authoring, that means
// a restart per edit, so in Gin's debug mode a middleware compares the template
// files with the ones last loaded and, when any was added, changed or removed,
// repeats the startup steps: page sets, standalone partials and the async query
// index. Going through the same code as startup is deliberate — a template that
// works after a reload also boots.
//
// Message catalogs and visoto.config are not reloaded.

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/render"
	"github.com/pdacton/visoto/internal/logger"
	"github.com/pdacton/visoto/internal/templates"
)

// templateReloader is the debug-mode HTML renderer: it delegates to the page sets
// loaded last and replaces them when the files on disk change.
type templateReloader struct {
	dir string

	mu      sync.Mutex
	current render.HTMLRender
	stamp   string // fingerprint of the files last loaded, successfully or not
	err     error  // why the last load failed; nil when current is up to date
}

// newTemplateReloader takes the fingerprint now, so create it before the initial
// load: an edit made in between then triggers a reload instead of being missed.
func newTemplateReloader(dir string) *templateReloader {
	return &templateReloader{dir: dir, stamp: templateStamp(dir)}
}

// serve sets the renderer used until the first change.
func (r *templateReloader) serve(current render.HTMLRender) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current = current
}

// Instance implements render.HTMLRender.
func (r *templateReloader) Instance(name string, data any) render.Render {
	r.mu.Lock()
	current := r.current
	r.mu.Unlock()
	return current.Instance(name, data)
}

// middleware reloads changed templates before the request is handled. While they
// are broken it answers with the error, so the mistake shows up in the browser
// rather than as a page that silently ignores the edit.
func (r *templateReloader) middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/static/") {
			return
		}
		if err := r.refresh(); err != nil {
			c.Header("Cache-Control", "no-store")
			c.String(http.StatusInternalServerError, "Template error (fix the file and reload the page):\n\n%v", err)
			c.Abort()
		}
	}
}

// refresh reloads if the files changed since the last attempt, and returns the
// outcome of that attempt. Concurrent requests wait for a running reload.
func (r *templateReloader) refresh() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	stamp := templateStamp(r.dir)
	if stamp == r.stamp {
		return r.err
	}
	r.stamp = stamp
	r.err = r.reload()
	if r.err != nil {
		logger.Get().Error("template reload failed", slog.String("error", r.err.Error()))
	} else {
		logger.Get().Info("templates reloaded")
	}
	return r.err
}

// reload builds everything derived from the template files and installs it only
// if all of it is valid. templates.Load panics on a broken template, which is
// right at startup but must not take down a running server.
func (r *templateReloader) reload() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%v", p)
		}
	}()
	idx, err := buildAsyncIndex(r.dir)
	if err != nil {
		return err
	}
	pages := templates.Load(r.dir, catalogs, siteLangs)
	if err := templates.InitPartials(catalogs, siteLangs); err != nil {
		return err
	}
	idx.install()
	r.current = pages
	return nil
}

// templateStamp fingerprints the template files by path, size and modification
// time. It stats through symlinks: the commercial edition's dev script links
// every file, and the link itself never changes. An unreadable file simply
// drops out of the fingerprint; the reload that follows reports it.
func templateStamp(dir string) string {
	var b strings.Builder
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".html" {
			return nil
		}
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%s|%d|%d\n", path, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}
