// Command otto-prompt prints what the chat would send a model for one question:
// the system prompt, the user prompt and the tier's tools, as JSON. The Otto
// evaluation (tests/otto) runs it; no model is called.
//
//	go run ./cmd/otto-prompt -endpoint lindas-cached -page / "How many cantons are there?"
package main

import (
	"encoding/json"
	"flag"
	"os"
	"time"

	"github.com/pdacton/visoto/internal/chat"
	"github.com/pdacton/visoto/internal/config"
)

func main() {
	endpoint := flag.String("endpoint", "", "endpoint slug")
	page := flag.String("page", "/", "page path")
	iri := flag.String("iri", "", "resource shown")
	title := flag.String("title", "", "page title")
	flag.Parse()

	cfg, err := config.Load("visoto.config")
	if err != nil {
		panic(err)
	}
	basic, full := chat.TierTools()
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"system": chat.SystemPrompt(cfg.Application.GetEndpointBySlug(*endpoint)),
		"user":   chat.UserPrompt(chat.Page{Path: *page, IRI: *iri, Title: *title}, "", time.Now(), flag.Arg(0)),
		"basic":  basic,
		"full":   full,
	})
}
