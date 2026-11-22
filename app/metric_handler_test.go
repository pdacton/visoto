package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/classstats"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/sparql"
)

// TestMetricHandlerReportsFailure: a count the endpoint cannot answer must come
// back as an "unavailable" card, never as "0" (a real count), never cached, and
// never later than the configured timeout.
func TestMetricHandlerReportsFailure(t *testing.T) {
	mustIndex(t) // before setupBnodeTree's chdir: the index reads ../templates

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"endpoint error", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}, "Count unavailable"},
		{"endpoint hangs", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		}, "Count timed out"},
		{"endpoint answers", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"head":{"vars":["count"]},"results":{"bindings":[{"count":{"type":"literal","value":"2094"}}]}}`)
		}, "2,094"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			r := setupBnodeTree(t, srv.URL)
			cfg.Application.Timeout = 1
			r.GET("/api/metric/:id", metricHandler)

			start := time.Now()
			w := get(r, "/api/metric/tripleCount?src=pages/home.html&lang=en")
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("took %s, want the 1s timeout to bound it", d)
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if !strings.Contains(body, tc.want) {
				t.Errorf("body lacks %q:\n%s", tc.want, body)
			}
			failed := tc.want != "2,094"
			if failed && w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("failed count is cacheable: Cache-Control %q", w.Header().Get("Cache-Control"))
			}
			if failed && !strings.Contains(body, `class="vs-metric-open sparql-endpoint-tripleCount"`) {
				t.Errorf("failed count lacks the open-query link:\n%s", body)
			}
		})
	}
}

// TestMetricHandlerUsesClassStatistics: a card naming its class takes the number
// from the class-statistics snapshot where the endpoint has one, and runs its
// own query on every other triple store.
func TestMetricHandlerUsesClassStatistics(t *testing.T) {
	mustIndex(t)
	stats := classTreeStore() // counts every class as 3
	defer stats.Close()
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"head":{"vars":["count"]},"results":{"bindings":[{"count":{"type":"literal","value":"7"}}]}}`)
	}))
	defer live.Close()

	r := setupBnodeTree(t, live.URL)
	ex := []config.Prefix{{Name: "ex", URI: "https://example.org/"}}
	cfg.Application.SparqlEndpoints = []config.SparqlEndpoint{
		{Name: "store", URL: stats.URL, Slug: "store", ClassStats: true, ParsedPrefixes: ex},
		{Name: "plain", URL: live.URL, Slug: "plain", ParsedPrefixes: ex},
	}
	cs, err := classstats.New(&cfg.Application, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Run(context.Background(), "store"); err != nil {
		t.Fatal(err)
	}
	saved := classStats
	classStats = cs
	t.Cleanup(func() { classStats = saved })
	r.GET("/api/metric/:id", resolveEndpoint(false), metricHandler)

	for _, tc := range []struct {
		name, url, want string
		fromStats       bool
	}{
		{"statistics endpoint", "/api/metric/tripleCount?src=pages/home.html&lang=en&endpoint=store&class=ex%3AA", "3", true},
		{"no class statistics", "/api/metric/tripleCount?src=pages/home.html&lang=en&endpoint=plain&class=ex%3AA", "7", false},
		{"card without class", "/api/metric/tripleCount?src=pages/home.html&lang=en&endpoint=plain", "7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get(r, tc.url)
			body := w.Body.String()
			// The number leads the fragment; from the statistics it is wrapped
			// in the tooltip span.
			number := body
			if i := strings.Index(number, `">`); tc.fromStats && i >= 0 {
				number = number[i+2:]
			}
			if w.Code != http.StatusOK || !strings.HasPrefix(number, tc.want+"<") {
				t.Fatalf("status %d, want count %s:\n%s", w.Code, tc.want, body)
			}
			if got := strings.Contains(body, "Daily class statistics"); got != tc.fromStats {
				t.Errorf("statistics tooltip present = %v, want %v:\n%s", got, tc.fromStats, body)
			}
			if !strings.Contains(body, "-metric-config") {
				t.Errorf("no query island for the Execute action:\n%s", body)
			}
		})
	}
}

func TestTrendIsCurrent(t *testing.T) {
	day := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format("2006-01-02") }
	for _, tc := range []struct {
		trend *classstats.Trend
		want  bool
	}{
		{nil, false},
		{&classstats.Trend{To: day(0)}, true},
		{&classstats.Trend{To: day(24 * time.Hour)}, true},
		{&classstats.Trend{To: day(5 * 24 * time.Hour)}, false},
	} {
		if got := trendIsCurrent(tc.trend); got != tc.want {
			t.Errorf("trendIsCurrent(%+v) = %v, want %v", tc.trend, got, tc.want)
		}
	}
}

// TestAddClassChangeWithoutStatistics: the column is always added, and stays
// empty on an endpoint that collects no class statistics.
func TestAddClassChangeWithoutStatistics(t *testing.T) {
	saved := classStats
	classStats = nil
	t.Cleanup(func() { classStats = saved })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/async-table/x", nil)
	result := sparql.QueryResult{
		Vars:     []string{"class"},
		Bindings: []map[string]sparql.Binding{{"class": {Type: "uri", Value: "https://example.org/A"}}},
	}
	addClassChange(c, &result, "class")
	if got := result.Vars; len(got) != 2 || got[1] != classChangeVar {
		t.Errorf("Vars = %v, want the %s column appended", got, classChangeVar)
	}
	if _, ok := result.Bindings[0][classChangeVar]; ok {
		t.Errorf("row got a change value without statistics: %v", result.Bindings[0])
	}
}
