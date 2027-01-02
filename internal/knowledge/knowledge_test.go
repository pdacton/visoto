package knowledge

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// Every page the handbook links to exists, or the assistant sends people to a 404.
func TestHelpLinksExist(t *testing.T) {
	routes := map[string]bool{"/search": true, "/monitoring": true, "/": true}
	for _, topic := range Topics() {
		for _, m := range regexp.MustCompile(`(/[\w-]+\.html|\]\((/[\w-]*)\))`).FindAllStringSubmatch(topic.Text, -1) {
			path := m[1]
			if m[2] != "" {
				path = m[2]
			}
			if routes[path] {
				continue
			}
			if _, err := os.Stat("../../templates/pages" + path); err != nil {
				t.Errorf("[%s] links to %s, which is no page", topic.ID, path)
			}
		}
	}
}

func TestHelp(t *testing.T) {
	if len(Topics()) < 10 {
		t.Fatalf("%d topics parsed", len(Topics()))
	}
	if text, ok := Help(" Graph "); !ok || !strings.Contains(text, ".visoto-graph.json") {
		t.Errorf("graph topic: %v %q", ok, text)
	}
	if text, ok := Help("nope"); ok || !strings.Contains(text, "- graph:") {
		t.Errorf("unknown topic should list the topics: %q", text)
	}
}

func TestDataGuide(t *testing.T) {
	if DataGuide(&config.SparqlEndpoint{Slug: "lindas-int", Tag: "lindas"}) == "" {
		t.Error("the tag's guide serves every endpoint of the group")
	}
	if DataGuide(&config.SparqlEndpoint{Slug: "../help", Tag: "none"}) != "" || DataGuide(nil) != "" {
		t.Error("no guide expected")
	}
}
