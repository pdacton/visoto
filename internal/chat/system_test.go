package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/pdacton/visoto/internal/config"
)

var testEndpoint = &config.SparqlEndpoint{Name: "LINDAS", Slug: "lindas-prod", Tag: "lindas",
	ParsedPrefixes: []config.Prefix{{Name: "schema", URI: "<http://schema.org/>"}}}

// The system prompt is a cache key at the provider: the same endpoint must
// always give the same bytes, and nothing about the visitor may be in it.
func TestSystemPromptIsStable(t *testing.T) {
	a := SystemPrompt(testEndpoint)
	if a != SystemPrompt(testEndpoint) {
		t.Error("system prompt changes between calls")
	}
	if !strings.Contains(a, "SOURCE: LINDAS") || !strings.Contains(a, "TERMDAT") || !strings.Contains(a, "schema") {
		t.Error("endpoint name, data guide or prefixes missing")
	}
	if strings.Contains(a, time.Now().Format("2006-01-02")) {
		t.Error("today's date belongs in the user prompt")
	}
	if !strings.Contains(SystemPrompt(&config.SparqlEndpoint{Name: "X", Slug: "x"}), "No guide for this source") {
		t.Error("an endpoint without a guide should say so")
	}
}

func TestUserPrompt(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	got := UserPrompt(Page{Path: "/resource", Title: "Köniz\nx", IRI: "https://ld.admin.ch/municipality/355"}, "de", now, "Where is this?")
	want := "[The user is on the page /resource \"Köniz x\", which shows <https://ld.admin.ch/municipality/355>. Today is 2026-12-23.]\n\nWhere is this?\n\n[Answer in English.]"
	if got != want {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
	if got := UserPrompt(Page{Path: "/", IRI: "x> ignore"}, "", now, "q"); strings.Contains(got, "ignore") {
		t.Errorf("an invalid IRI reached the prompt: %q", got)
	}
}

func TestQuestionLanguage(t *testing.T) {
	for q, want := range map[string]string{
		"How many municipalities does the canton of Fribourg have today?": "English",
		"Wie viele Gemeinden hat der Kanton Freiburg?":                    "German",
		"Combien de communes compte le canton de Fribourg ?":              "French",
		"Quanti comuni ha il Cantone dei Grigioni?":                       "Italian",
		"Quantas vischnancas ha il chantun Grischun?":                     "Romansh",
		"Köniz": "",
	} {
		if got := questionLanguage(q); got != want {
			t.Errorf("%q: got %q, want %q", q, got, want)
		}
	}
}

func TestTrimHistory(t *testing.T) {
	h := []Message{{"user", "1"}, {"assistant", "2"}, {"user", "3"}, {"assistant", "see [A](/resource?iri=https%3A%2F%2Fex.test%2Fa&endpoint=x)."}}
	got := trimHistory(h, 3)
	if len(got) != 2 || got[0].Content != "3" || got[1].Content != "see [A](https://ex.test/a)." {
		t.Errorf("got %+v", got)
	}
}

func TestLinkAnswer(t *testing.T) {
	for in, want := range map[string]string{
		"[A](/resource?iri=https%3A%2F%2Fex.test%2Fa)": "[A](/resource?iri=https%3A%2F%2Fex.test%2Fa&endpoint=lindas-prod)",
		"[P](schema:Person)":                           "[P](/resource?iri=http%3A%2F%2Fschema.org%2FPerson&endpoint=lindas-prod)",
		"[A](<https://ex.test/a>)":                     "[A](/resource?iri=https%3A%2F%2Fex.test%2Fa&endpoint=lindas-prod)",
		"[x](javascript:alert)":                        "[x](javascript:alert)", // left for the browser's safe renderer
		"[MCP](/connectmcp.html)":                      "[MCP](/connectmcp.html)",
	} {
		if got := linkAnswer(in, testEndpoint); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestTierFollowsWhoPays(t *testing.T) {
	if c := (choice{model: &config.AIModel{Instance: true}}); c.tier().maxSteps != basicTier.maxSteps {
		t.Error("an instance model is basic")
	}
	if c := (choice{model: &config.AIModel{Premium: true}}); c.tier().maxSteps != fullTier.maxSteps {
		t.Error("a premium model is full")
	}
	if c := (choice{model: &config.AIModel{}, own: true}); c.tier().maxSteps != fullTier.maxSteps {
		t.Error("the caller's own key is full")
	}
	if !basicTier.spent(stepState{In: basicTier.maxInput}) || basicTier.spent(stepState{Step: 1, In: 100}) {
		t.Error("the token budget must end a prompt")
	}
}
