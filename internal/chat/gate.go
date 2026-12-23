package chat

import (
	"context"

	"github.com/pdacton/visoto/internal/config"
)

// Gate decides who may use which model with whose key, and hears about the
// usage (architecture §6). The open-source build uses openGate; the
// commercial edition installs its own through app.Host.SetChatGate.
type Gate interface {
	// Grant decides one configured model for the caller. key is the caller's
	// own key for the model's provider, or "" for the instance key. A refusal
	// carries a reason the browser shows: ReasonSignIn, ReasonPremium,
	// ReasonNoKey or ReasonQuota.
	Grant(ctx context.Context, m ModelInfo) (key string, ok bool, reason string)
	// Record reports one step's token usage. It never sees content.
	Record(ctx context.Context, u Usage)
	// Subject names the caller ("" when anonymous); a prompt's steps must all
	// come from the same caller.
	Subject(ctx context.Context) string
}

// Refusal reasons a Gate returns; the browser translates them.
const (
	ReasonSignIn  = "sign_in" // the chat needs an account (AG-16)
	ReasonPremium = "premium" // the model needs the premium plan
	ReasonNoKey   = "no_key"  // the model needs the caller's own key
	ReasonQuota   = "quota"   // the caller's quota for this model is used up
	ReasonRetired = "retired" // the requested model is not configured (any more)
)

// ModelInfo is what a Gate needs to know about a model.
type ModelInfo struct {
	ID       string
	Provider string // the [ai.providers] name, the key a user's own key is stored under
	Instance bool   // the instance key may pay
	Premium  bool   // instance use needs premium
	BYO      bool   // the provider takes users' own keys
}

// Usage is one step's tokens.
type Usage struct {
	Model     string
	Own       bool // the caller's key paid
	Premium   bool // a premium instance model (counted apart for quotas)
	FirstStep bool // the step that began a prompt (rate limits count prompts)
	Input     int  // cached tokens included
	Cached    int  // the part of Input read from the provider's prompt cache, at about a tenth of the price
	Output    int
}

func modelInfo(ai *config.AIConfig, m *config.AIModel) ModelInfo {
	p, _ := ai.ProviderOf(m)
	return ModelInfo{ID: m.ID, Provider: m.Provider, Instance: m.Instance, Premium: m.Premium, BYO: p.BYO}
}

// openGate is the open-source default: everyone may use every non-premium
// instance model on the instance key; nothing is recorded.
type openGate struct{}

func (openGate) Grant(_ context.Context, m ModelInfo) (string, bool, string) {
	switch {
	case !m.Instance:
		return "", false, ReasonNoKey
	case m.Premium:
		return "", false, ReasonPremium
	}
	return "", true, ""
}

func (openGate) Record(context.Context, Usage)  {}
func (openGate) Subject(context.Context) string { return "" }
