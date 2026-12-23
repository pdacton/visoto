package chat

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// The step protocol (architecture §4) keeps no conversation on the server
// (AG-28): between steps the in-flight provider messages travel in the
// browser as a signed state token. The signature binds the model, whose key
// pays, the caller, the step count and an expiry, so the browser cannot
// raise the step cap, swap the model or replay someone else's prompt — and
// cannot slip fake tool results into the conversation.

const stateTTL = 10 * time.Minute

// stepState is the token's payload.
type stepState struct {
	V       int    `json:"v"`
	Model   string `json:"m"`           // model id
	Own     bool   `json:"o"`           // the caller's key pays
	Subject string `json:"s,omitempty"` // the caller, when known
	Step    int    `json:"n"`           // model turns so far
	Expires int64  `json:"e"`           // unix seconds
	In      int    `json:"i"`           // input tokens so far
	Out     int    `json:"u"`           // output tokens so far
	Cached  int    `json:"r,omitempty"` // the part of In read from the prompt cache
	Notice  string `json:"x,omitempty"` // fallback notice, shown with the answer
	// Endpoint is the slug the tools run on, fixed when the prompt began.
	Endpoint string          `json:"p,omitempty"`
	Conv     json.RawMessage `json:"c"` // the adapter's state()
}

var (
	errStateInvalid = errors.New("chat state: invalid signature or format")
	errStateExpired = errors.New("chat state: expired")
)

// signer seals and opens state tokens with an HMAC-SHA256 key that lives
// only in this process: a restart ends the prompts in flight, which costs
// the user one retry and keeps key management out of the core.
type signer struct{ key []byte }

func newSigner() signer {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic("chat: no randomness for the state key: " + err.Error())
	}
	return signer{key: k}
}

var b64 = base64.RawURLEncoding

func (s signer) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(payload)
	return m.Sum(nil)
}

func (s signer) seal(st stepState) (string, error) {
	st.V = 1
	payload, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(s.mac(payload)), nil
}

func (s signer) open(token string, now time.Time) (stepState, error) {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return stepState{}, errStateInvalid
	}
	payload, err1 := b64.DecodeString(p)
	mac, err2 := b64.DecodeString(sig)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, s.mac(payload)) {
		return stepState{}, errStateInvalid
	}
	var st stepState
	if err := json.Unmarshal(payload, &st); err != nil || st.V != 1 {
		return stepState{}, errStateInvalid
	}
	if now.Unix() > st.Expires {
		return stepState{}, errStateExpired
	}
	return st, nil
}
