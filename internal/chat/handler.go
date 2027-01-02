package chat

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pdacton/visoto/internal/config"
	"github.com/pdacton/visoto/internal/logger"
)

// Handler returns the /api/chat handler. app resolves the request's endpoint
// slug; ai lists the models (config [ai]); tools is the Visoto MCP server,
// called in-process with the caller's context; gate decides who may use which
// model with whose key (nil, or a nil Gate: the open-source default).
func Handler(app *config.ApplicationConfig, ai *config.AIConfig, tools ToolHost, gate func() Gate) gin.HandlerFunc {
	h := &handler{app: app, ai: ai, tools: tools, gate: gate, sign: newSigner(), now: time.Now}
	return h.serve
}

type handler struct {
	app   *config.ApplicationConfig
	ai    *config.AIConfig
	tools ToolHost
	gate  func() Gate
	sign  signer
	now   func() time.Time
}

func (h *handler) currentGate() Gate {
	if h.gate != nil {
		if g := h.gate(); g != nil {
			return g
		}
	}
	return openGate{}
}

// choice is the model that answers a request and the key that pays.
type choice struct {
	model    *config.AIModel
	provider config.AIProvider
	key      string
	own      bool // the caller's key, not the instance's
}

// grant asks the gate about one model. The caller's own key wins whenever
// the gate returns one (AG-20); otherwise the instance key pays.
func (h *handler) grant(ctx context.Context, m *config.AIModel) (choice, bool, string) {
	p, ok := h.ai.ProviderOf(m)
	if !ok {
		return choice{}, false, ReasonRetired
	}
	key, ok, reason := h.currentGate().Grant(ctx, modelInfo(h.ai, m))
	switch {
	case !ok:
		return choice{}, false, reason
	case key != "":
		return choice{model: m, provider: p, key: key, own: true}, true, ""
	case !m.Instance || p.Key == "":
		return choice{}, false, ReasonNoKey
	}
	return choice{model: m, provider: p, key: p.Key}, true, ""
}

// pick chooses the model for a prompt's first step (AG-13): the requested
// one if the caller may use it, else the instance default with a notice
// saying why, else a refusal reason.
func (h *handler) pick(ctx context.Context, requested string) (ch choice, notice, refusal string) {
	def := h.ai.DefaultModel()
	if requested != "" && (def == nil || requested != def.ID) {
		reason := ReasonRetired
		if m := h.ai.Model(requested); m != nil {
			var ok bool
			if ch, ok, reason = h.grant(ctx, m); ok {
				return ch, "", ""
			}
		}
		notice = "fallback:" + reason
		if def == nil {
			return choice{}, "", reason
		}
	}
	if def == nil {
		return choice{}, "", ReasonNoKey
	}
	ch, ok, reason := h.grant(ctx, def)
	if !ok {
		return choice{}, "", reason
	}
	return ch, notice, ""
}

// serve runs one step of a prompt (architecture §4): one model turn plus the
// tools it asked for. The browser posts again with the returned state until
// the status is "done".
func (h *handler) serve(c *gin.Context) {
	log := logger.Get()
	ctx := c.Request.Context()
	gate := h.currentGate()

	var req ChatRequest
	if err := c.BindJSON(&req); err != nil {
		log.Error("invalid chat request", slog.String("error", err.Error()))
		c.JSON(http.StatusBadRequest, ChatResponse{Error: "Invalid request format"})
		return
	}
	subject := gate.Subject(ctx)

	var (
		ch   choice
		st   stepState
		conv conversation
		err  error
	)
	if req.State == "" {
		var notice, refusal string
		if ch, notice, refusal = h.pick(ctx, req.Model); refusal != "" {
			h.refuse(c, refusal)
			return
		}
		if conv, err = h.begin(c, req, ch); err != nil {
			return // begin answered
		}
		st = stepState{Model: ch.model.ID, Own: ch.own, Subject: subject, Notice: notice, Endpoint: h.endpoint(req.Endpoint).Slug}
	} else {
		st, err = h.sign.open(req.State, h.now())
		// The model, whose key pays and the caller must still be what they were
		// when the prompt began; a change (key removed, premium lost, signed
		// out) ends the prompt rather than continuing on other terms.
		if err == nil {
			m := h.ai.Model(st.Model)
			ok := m != nil && st.Subject == subject
			if ok {
				ch, ok, _ = h.grant(ctx, m)
			}
			if !ok || ch.own != st.Own {
				err = errStateInvalid
			}
		}
		if err == nil {
			if ad, ok := adapters[ch.provider.Adapter]; ok {
				conv, err = ad.resume(h.params(ch), st.Conv)
			} else {
				err = errStateInvalid
			}
		}
		if err != nil {
			log.Info("chat: state refused", slog.String("error", err.Error()))
			c.JSON(http.StatusConflict, ChatResponse{Error: "This answer could not be continued. Please ask again.", Code: "state"})
			return
		}
	}

	// The last step the tier allows answers from what the tools found so far,
	// rather than ending in an error while the model still wants tools.
	t := ch.tier()
	last := t.spent(st)
	if last {
		conv.finalTurn()
	}
	r, err := step(ctx, conv, t.runner(h.tools, st.Endpoint), t.toolResult)
	gate.Record(ctx, Usage{Model: ch.model.ID, Own: ch.own, Premium: ch.model.Premium, FirstStep: req.State == "", Input: r.usage.input, Cached: r.usage.cached, Output: r.usage.output})
	st.Step++
	st.In += r.usage.input
	st.Out += r.usage.output
	st.Cached += r.usage.cached
	if err == nil && !r.done && last {
		err = providerError(CodeNoAnswer, "no final response after %d model turns", st.Step)
	}
	if err != nil || r.done {
		log.Info("chat request",
			slog.String("model", ch.model.ID), slog.Bool("ownKey", ch.own), slog.Int("steps", st.Step),
			slog.Int("inputTokens", st.In), slog.Int("cachedTokens", st.Cached), slog.Int("outputTokens", st.Out),
			slog.String("result", resultCode(err)))
	}
	if err != nil {
		h.fail(c, ch, err)
		return
	}
	if r.done {
		c.JSON(http.StatusOK, ChatResponse{Status: "done", Response: linkAnswer(r.answer, h.endpoint(st.Endpoint)), Model: ch.model.ID, Key: keySource(ch.own), Notice: st.Notice})
		return
	}

	st.Expires = h.now().Add(stateTTL).Unix()
	if st.Conv, err = conv.state(); err == nil {
		var token string
		if token, err = h.sign.seal(st); err == nil {
			c.JSON(http.StatusOK, ChatResponse{Status: "working", State: token, Progress: r.progress, Model: ch.model.ID})
			return
		}
	}
	log.Error("chat: cannot seal state", slog.String("error", err.Error()))
	c.JSON(http.StatusInternalServerError, ChatResponse{Error: "Visoto could not continue this answer because of an internal error. Please ask again.", Code: "internal"})
}

func (h *handler) params(ch choice) startParams {
	return startParams{baseURL: ch.provider.BaseURL, model: ch.model.APIModel, key: ch.key, effort: ch.tier().effort}
}

// endpoint is the configured endpoint with that slug, else the default one;
// without any it is empty, never nil.
func (h *handler) endpoint(slug string) *config.SparqlEndpoint {
	if ep := h.app.GetEndpointBySlug(slug); ep != nil {
		return ep
	}
	if ep := h.app.DefaultEndpoint(); ep != nil {
		return ep
	}
	return &config.SparqlEndpoint{}
}

func keySource(own bool) string {
	if own {
		return "user"
	}
	return "instance"
}

// begin starts a prompt: the endpoint's system prompt, the history, the
// question with the page it was asked on, and the tier's tools. On failure it
// has answered.
func (h *handler) begin(c *gin.Context, req ChatRequest, ch choice) (conversation, error) {
	ad, ok := adapters[ch.provider.Adapter]
	if !ok {
		logger.Get().Error("chat: adapter not available", slog.String("adapter", ch.provider.Adapter), slog.String("model", ch.model.ID))
		c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured", Code: "not_configured"})
		return nil, errors.New("no adapter")
	}
	t := ch.tier()
	p := h.params(ch)
	p.system = SystemPrompt(h.endpoint(req.Endpoint))
	p.history = trimHistory(req.History, t.history)
	p.prompt = UserPrompt(req.Page, req.AcceptLanguage, h.now(), req.Message)
	if ch.model.UsesTools() {
		var err error
		if p.tools, err = toolDecls(c.Request.Context(), h.tools, t); err != nil {
			logger.Get().Error("chat: cannot list MCP tools", slog.String("error", err.Error()))
			c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured", Code: "not_configured"})
			return nil, err
		}
	}
	return ad.start(p), nil
}

// refuse answers a prompt no model may serve for this caller.
func (h *handler) refuse(c *gin.Context, reason string) {
	switch reason {
	case ReasonSignIn:
		c.JSON(http.StatusUnauthorized, ChatResponse{Error: "Sign in to ask questions.", Code: reason})
	case ReasonQuota:
		c.JSON(http.StatusTooManyRequests, ChatResponse{Error: "Your chat quota for today is used up.", Code: reason})
	case ReasonPremium, ReasonNoKey:
		c.JSON(http.StatusForbidden, ChatResponse{Error: "No chat model is available to you.", Code: reason})
	default:
		logger.Get().Error("chat: no model available", slog.String("reason", reason))
		c.JSON(http.StatusServiceUnavailable, ChatResponse{Error: "Chat service is not configured", Code: "not_configured"})
	}
}

func resultCode(err error) string {
	if err == nil {
		return "ok"
	}
	return errorCode(err)
}

// fail answers a failed model call (AG-22). A problem with the caller's own
// key is theirs to fix and named as such; one with the instance key is the
// operator's, so the visitor only learns the chat is unavailable. Code lets
// the browser show the message in the page's language.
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
		c.JSON(http.StatusTooManyRequests, ChatResponse{Model: ch.model.ID, Error: "Rate limit reached. Please wait " + wait + " and try again.", Code: code})
	case CodeRefused:
		c.JSON(http.StatusUnprocessableEntity, ChatResponse{Model: ch.model.ID, Error: "The model declined to answer this request.", Code: code})
	case CodeInvalidKey, CodeNoModelAccess, CodeSpendingLimit:
		if !ch.own {
			c.JSON(http.StatusServiceUnavailable, ChatResponse{Model: ch.model.ID, Error: "The chat is not available right now. Please try again later.", Code: "unavailable"})
			return
		}
		msg := map[string]string{
			CodeInvalidKey:    "Your API key for " + label + " was rejected. Check it on your account page.",
			CodeNoModelAccess: "Your API key cannot use " + label + ". Check its permissions with the provider.",
			CodeSpendingLimit: "Your account with the provider of " + label + " has no credit left.",
		}[code]
		c.JSON(http.StatusBadRequest, ChatResponse{Model: ch.model.ID, Error: msg, Code: code})
	case CodeOverloaded:
		c.JSON(http.StatusServiceUnavailable, ChatResponse{Model: ch.model.ID, Error: label + " is overloaded right now. Please try again in a few minutes.", Code: code})
	case CodeTimeout:
		c.JSON(http.StatusGatewayTimeout, ChatResponse{Model: ch.model.ID, Error: label + " took too long to answer. Please try again, or ask a simpler question.", Code: code})
	case CodeUnreachable:
		c.JSON(http.StatusBadGateway, ChatResponse{Model: ch.model.ID, Error: "Visoto cannot reach " + label + " right now. Please try again later.", Code: code})
	case CodeNoAnswer:
		c.JSON(http.StatusInternalServerError, ChatResponse{Model: ch.model.ID, Error: label + " did not come up with an answer. Try a more specific question.", Code: code})
	default:
		c.JSON(http.StatusBadGateway, ChatResponse{Model: ch.model.ID, Error: label + " reported an unexpected error. Please try again; if it keeps happening, rephrase the question or start a new conversation.", Code: CodeProvider})
	}
}
