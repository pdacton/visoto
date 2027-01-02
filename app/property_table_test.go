package app

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/config"
)

// The smallest of the built-in, requested and endpoint limits applies.
func TestPropertyTableRowLimit(t *testing.T) {
	saved := cfg
	t.Cleanup(func() { cfg = saved })
	cfg = &config.Config{}
	for _, tc := range []struct {
		query    string
		endpoint int
		want     int
	}{
		{"", 0, defaultMaxWorkingSet},
		{"&max=5000", 0, 5000},
		{"&max=5000", 1000, 1000},
		{"&max=200", 1000, 200},
		{"", 1000, 1000},
		{"&max=999999", 0, defaultMaxWorkingSet},
		{"&max=-1", 1000, 1000},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/?iri=http://ex/C"+tc.query, nil)
		c.Set(activeEndpointKey, &config.SparqlEndpoint{URL: "http://ex/sparql", PropertyTableRows: tc.endpoint})
		req, _, err := propertyTableRequest(c)
		if err != nil || req.Max != tc.want {
			t.Errorf("%q with endpoint limit %d: max %d, %v; want %d", tc.query, tc.endpoint, req.Max, err, tc.want)
		}
	}
}
