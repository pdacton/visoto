package chat

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/pdacton/visoto/internal/config"
)

// Live provider checks, skipped unless VISOTO_LIVE_AI=1. They spend a few
// tokens on the real APIs:
//
//	VISOTO_LIVE_AI=1 GEMINI_API_KEY=… go test ./internal/chat -run Live -v
func TestLiveOpenAIAdapterOnGemini(t *testing.T) {
	key := os.Getenv("GEMINI_API_KEY")
	if os.Getenv("VISOTO_LIVE_AI") != "1" || key == "" {
		t.Skip("set VISOTO_LIVE_AI=1 and GEMINI_API_KEY")
	}
	tools := &fakeTools{result: `{"count": 26}`}
	out, used, err := ask(t, openaiAdapter{}, startParams{
		baseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
		model:   "gemini-3.1-flash-lite-preview",
		key:     key,
		system:  "Answer with the tools; never guess numbers.",
		prompt:  "How many instances of https://schema.org/AdministrativeArea are there? Call count_instances.",
	}, tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("answer %q, usage %+v, tools %v", out, used, tools.calls)
	if len(tools.calls) == 0 || !strings.Contains(out, "26") || used.input == 0 {
		t.Errorf("expected a tool call and the tool's number in the answer")
	}
	if err := CheckKey(context.Background(), config.AIProvider{Adapter: config.AdapterOpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai"}, "bad-key"); err == nil {
		t.Errorf("bad key accepted: %v", err)
	}
}

// VISOTO_LIVE_AI=1 INFOMANIAK_PRODUCT_ID=… INFOMANIAK_API_KEY=… go test ./internal/chat -run Live -v
func TestLiveOpenAIAdapterOnApertus(t *testing.T) {
	product, key := os.Getenv("INFOMANIAK_PRODUCT_ID"), os.Getenv("INFOMANIAK_API_KEY")
	if os.Getenv("VISOTO_LIVE_AI") != "1" || product == "" || key == "" {
		t.Skip("set VISOTO_LIVE_AI=1, INFOMANIAK_PRODUCT_ID and INFOMANIAK_API_KEY")
	}
	baseURL := "https://api.infomaniak.com/2/ai/" + product + "/openai/v1"
	tools := &fakeTools{result: `{"results": [{"label": "Bern", "iri": "https://ld.admin.ch/municipality/351"}]}`}
	out, used, err := ask(t, openaiAdapter{}, startParams{
		baseURL: baseURL,
		model:   "swiss-ai/Apertus-v1.5-70B",
		key:     key,
		system:  "Answer with the tools; never guess numbers.",
		prompt:  "What is the IRI of the municipality labelled Bern? Call search_by_label.",
	}, tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("answer %q, usage %+v, tools %v", out, used, tools.calls)
	if len(tools.calls) == 0 || !strings.Contains(out, "351") || used.input == 0 {
		t.Errorf("expected a tool call and the tool's number in the answer")
	}
	if err := CheckKey(context.Background(), config.AIProvider{Adapter: config.AdapterOpenAI, BaseURL: baseURL}, "bad-key"); err == nil {
		t.Errorf("bad key accepted: %v", err)
	}
}
