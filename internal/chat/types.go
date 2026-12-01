package chat

// ChatRequest represents the incoming chat request from the frontend
type ChatRequest struct {
	ResourceIRI    string                 `json:"resourceIRI"`
	Message        string                 `json:"message"`
	History        []Message              `json:"history"`
	Data           map[string]interface{} `json:"data"`
	AcceptLanguage string                 `json:"acceptLanguage"`
	// Endpoint is the slug of the active endpoint. The handler resolves it
	// against the config; an endpoint URL never comes from the browser.
	Endpoint string `json:"endpoint"`
	// State continues a prompt: the signed token of the previous step's
	// "working" response. Empty on a prompt's first step.
	State string `json:"state,omitempty"`
	// Model is the id of the model the caller chose; empty or unusable →
	// the instance default, with a notice.
	Model string `json:"model,omitempty"`

	endpointName string // resolved from Endpoint by the handler
}

// Message represents a single chat message in the conversation history
type Message struct {
	Role    string `json:"role"`    // "user" or "assistant"
	Content string `json:"content"` // message text
}

// ChatResponse represents the API response sent back to the frontend
// Status is "working" (post State back for the next step) or "done".
type ChatResponse struct {
	Status   string   `json:"status,omitempty"`
	Response string   `json:"response,omitempty"` // done: the answer
	State    string   `json:"state,omitempty"`    // working: the signed state token
	Progress []string `json:"progress,omitempty"` // working: tools this step ran
	Model    string   `json:"model,omitempty"`    // the model answering (id)
	Key      string   `json:"key,omitempty"`      // done: "user" or "instance" — whose key paid
	Notice   string   `json:"notice,omitempty"`   // done: "fallback:<reason>" when another model answered
	Error    string   `json:"error,omitempty"`    // English message
	Code     string   `json:"code,omitempty"`     // machine code for Error, translated by the browser
}

// --- Gemini API types ---

type geminiRequest struct {
	Contents   []geminiContent   `json:"contents"`
	Tools      []geminiTool      `json:"tools,omitempty"`
	ToolConfig *geminiToolConfig `json:"toolConfig,omitempty"`
}

// geminiToolConfig controls how the model uses tools.
// Mode "AUTO" lets the model decide; "ANY" forces a tool call; "NONE" disables tools.
type geminiToolConfig struct {
	FunctionCallingConfig geminiFunctionCallingConfig `json:"functionCallingConfig"`
}

type geminiFunctionCallingConfig struct {
	Mode string `json:"mode"` // "AUTO", "ANY", or "NONE"
}

type geminiContent struct {
	Role  string       `json:"role"` // "user" or "model"
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	Thought          bool                    `json:"thought,omitempty"`
	ThoughtSignature string                  `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type geminiFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiTool struct {
	FunctionDeclarations []geminiFunctionDecl `json:"function_declarations"`
}

type geminiFunctionDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"` // JSON Schema (OpenAPI subset)
}

type geminiResponse struct {
	Candidates    []geminiCandidate   `json:"candidates"`
	UsageMetadata geminiUsageMetadata `json:"usageMetadata"`
}

type geminiCandidate struct {
	Content geminiContent `json:"content"`
}

type geminiUsageMetadata struct {
	PromptTokenCount     int `json:"promptTokenCount"`
	CandidatesTokenCount int `json:"candidatesTokenCount"`
	ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
}
