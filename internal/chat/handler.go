package chat

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/logger"
)

// Credentials is an AI provider key the caller brings (commercial edition,
// UA-50). Provider is "anthropic"; other providers' keys are ignored here.
type Credentials struct {
	Provider string
	APIKey   string
}

// CredentialsFunc returns the caller's own provider key, if any. ctx is the
// HTTP request's context.
type CredentialsFunc func(ctx context.Context) (Credentials, bool)

// Handler returns the /api/chat handler. app resolves the request's endpoint
// slug; ai lists the models (config [ai]); tools is the Visoto MCP server,
// called in-process with the caller's context. creds, when it returns an Anthropic key for the caller, makes
// the request use the first Anthropic model that allows own keys, paid by
// that key; otherwise the instance default model answers.
//
// Transitional (roadmap 1.2): which model answers is decided here until the
// model picker and the ChatGate extension point take over (1.6).
func Handler(app *config.ApplicationConfig, ai *config.AIConfig, tools ToolHost, creds func() CredentialsFunc) gin.HandlerFunc {
	h := &handler{app: app, ai: ai, tools: tools, creds: creds}
	return h.serve
}

type handler struct {
	app   *config.ApplicationConfig
	ai    *config.AIConfig
	tools ToolHost
	creds func() CredentialsFunc
}

// choice is the model that answers a request and the key that pays.
type choice struct {
	model    *config.AIModel
	provider config.AIProvider
	key      string
	own      bool // the caller's key, not the instance's
}

// pick chooses the model for a caller: their own Anthropic key on the first
// Anthropic model that allows own keys, else the instance default.
func (h *handler) pick(ctx context.Context) (choice, bool) {
	if h.creds != nil {
		if f := h.creds(); f != nil {
			if k, ok := f(ctx); ok && k.Provider == config.AdapterAnthropic && k.APIKey != "" {
				for i := range h.ai.Models {
					m := &h.ai.Models[i]
					if p, ok := h.ai.ProviderOf(m); ok && p.Adapter == config.AdapterAnthropic && p.BYO {
						return choice{model: m, provider: p, key: k.APIKey, own: true}, true
					}
				}
			}
		}
	}
	if m := h.ai.DefaultModel(); m != nil {
		if p, ok := h.ai.ProviderOf(m); ok && p.Key != "" {
			return choice{model: m, provider: p, key: p.Key}, true
		}
	}
	return choice{}, false
}

func (h *handler) serve(c *gin.Context) {
	log := logger.Get()

	ch, ok := h.pick(c.Request.Context())
	if !ok {
		log.Error("chat: no model configured (no [ai] default and no gemini_api_key)")
		c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured"})
		return
	}
	ad, ok := adapters[ch.provider.Adapter]
	if !ok {
		log.Error("chat: adapter not available", slog.String("adapter", ch.provider.Adapter), slog.String("model", ch.model.ID))
		c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured"})
		return
	}

	var req ChatRequest
	if err := c.BindJSON(&req); err != nil {
		log.Error("invalid chat request", slog.String("error", err.Error()))
		c.JSON(http.StatusBadRequest, ChatResponse{Error: "Invalid request format"})
		return
	}
	ep := h.app.GetEndpointBySlug(req.Endpoint)
	if ep == nil {
		ep = h.app.DefaultEndpoint()
	}
	if ep != nil {
		req.endpointName = ep.Name
	}
	dataJSON, err := marshalData(req.Data)
	if err != nil {
		c.JSON(http.StatusBadRequest, ChatResponse{Error: "Invalid request format"})
		return
	}

	p := startParams{
		baseURL: ch.provider.BaseURL,
		model:   ch.model.APIModel,
		key:     ch.key,
		system:  buildSystemPrompt(req.AcceptLanguage, req.endpointName, dataJSON),
		history: req.History,
		prompt:  req.Message,
	}
	if ch.model.UsesTools() {
		if p.tools, err = toolDecls(c.Request.Context(), h.tools); err != nil {
			log.Error("chat: cannot list MCP tools", slog.String("error", err.Error()))
			c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured"})
			return
		}
	}

	answer, used, err := runLoop(c.Request.Context(), ad.start(p), h.tools.ChatCall)
	log.Info("chat request",
		slog.String("model", ch.model.ID), slog.Bool("ownKey", ch.own),
		slog.Int("inputTokens", used.input), slog.Int("outputTokens", used.output),
		slog.String("result", resultCode(err)))
	if err != nil {
		h.fail(c, ch, err)
		return
	}
	c.JSON(http.StatusOK, ChatResponse{Response: answer})
}

func resultCode(err error) string {
	if err == nil {
		return "ok"
	}
	return errorCode(err)
}

// fail answers a failed request (AG-22). A problem with the caller's own key
// is theirs to fix and named as such; one with the instance key is the
// operator's, so the visitor only learns the chat is unavailable.
func (h *handler) fail(c *gin.Context, ch choice, err error) {
	log := logger.Get()
	if errors.Is(err, context.Canceled) {
		log.Debug("chat request canceled by the client")
		return
	}
	label := ch.model.Label
	code := errorCode(err)
	log.Error("chat API call failed", slog.String("model", ch.model.ID), slog.Bool("ownKey", ch.own), slog.String("error", err.Error()))

	switch code {
	case CodeRateLimited:
		wait := "a moment"
		var e *Error
		if errors.As(err, &e) && e.RetryAfter != "" {
			wait = e.RetryAfter
		}
		c.JSON(http.StatusTooManyRequests, ChatResponse{Error: "Rate limit reached. Please wait " + wait + " and try again."})
	case CodeRefused:
		c.JSON(http.StatusUnprocessableEntity, ChatResponse{Error: "The model declined to answer this request."})
	case CodeInvalidKey, CodeNoModelAccess, CodeSpendingLimit:
		if !ch.own {
			c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "The chat is not available right now. Please try again later."})
			return
		}
		msg := map[string]string{
			CodeInvalidKey:    "Your API key for " + label + " was rejected. Check it on your account page.",
			CodeNoModelAccess: "Your API key cannot use " + label + ". Check its permissions with the provider.",
			CodeSpendingLimit: "Your account with the provider of " + label + " has no credit left.",
		}[code]
		c.JSON(http.StatusBadRequest, ChatResponse{Error: msg})
	default:
		c.JSON(http.StatusInternalServerError, ChatResponse{Error: "Failed to generate response. Please try again."})
	}
}
