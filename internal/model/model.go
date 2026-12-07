// Package model is the language model of the server, in its own words: the roles a model plays,
// what a request asks and what a response gives. Each implementation runs the models of one type of
// provider and lives in a sub-package named after its technology (claudecode).
package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Role is what a model is used for, whatever runs it.
type Role string

const (
	// Fast rewrites a message into searches, where every second counts.
	Fast Role = "fast"
	// Strong selects the recall, writes the journal and the end of a session.
	Strong Role = "strong"
)

// Roles returns every role, in the order the configuration lists them.
func Roles() []Role {
	return []Role{Fast, Strong}
}

// Effort is how hard a model thinks before it answers: more effort answers hard requests better,
// and later.
type Effort string

const (
	// EffortLow thinks little, for requests where every second counts.
	EffortLow Effort = "low"
	// EffortMedium thinks as much as most requests need.
	EffortMedium Effort = "medium"
	// EffortHigh thinks at length, for requests that are hard and can wait.
	EffortHigh Effort = "high"
)

// Efforts returns every effort, from the least to the most.
func Efforts() []Effort {
	return []Effort{EffortLow, EffortMedium, EffortHigh}
}

// DefaultEffort is the effort of a request of a model of role that names none: low for Fast,
// whose answers someone waits for, medium for Strong. An unknown role has none.
func DefaultEffort(role Role) Effort {
	switch role {
	case Fast:
		return EffortLow
	case Strong:
		return EffortMedium
	default:
		return ""
	}
}

// DefaultTimeout bounds a request that sets no timeout of its own: a call that hangs must not hold
// the work that waits for it.
const DefaultTimeout = 2 * time.Minute

var (
	// ErrInvalidRequest is a request that cannot be sent; nothing reached the provider.
	ErrInvalidRequest = errors.New("MODEL_INVALID_REQUEST")
	// ErrUnavailable is a model that cannot answer any call until someone acts on the server: its
	// program is missing or too old, or the credentials and keys it runs with cannot be read. The
	// request is not at fault: the work that made it may wait and send it again.
	ErrUnavailable = errors.New("MODEL_UNAVAILABLE")
	// ErrCredentialsUnavailable is a provider that cannot answer with the credentials the request
	// runs with until someone acts or the network comes back: those the person of the request gave,
	// or the server's own for the work of no person or of a person who gave none. It refuses them
	// (ErrCredentialsRefused), it does not know the model at their address, that address cannot be
	// reached, or they failed so lately that they are not tried again yet. Other credentials never
	// stand in for them, and the calls with other credentials go on: the work that runs with them
	// alone may wait and send the request again. It is never ErrUnavailable.
	ErrCredentialsUnavailable = errors.New("MODEL_CREDENTIALS_UNAVAILABLE")
	// ErrCredentialsRefused is a provider that refused the credentials the request runs with, a key
	// or an account, or refused them lately and is not asked with them again yet. It comes with
	// ErrCredentialsUnavailable.
	ErrCredentialsRefused = errors.New("MODEL_CREDENTIALS_REFUSED")
	// ErrFailed is a call that failed in a way another try may not repeat: an error of the API, a
	// busy provider, an answer that cannot be read or does not follow the schema.
	ErrFailed = errors.New("MODEL_FAILED")
	// ErrTimeout is a call that got no answer within the timeout of its request.
	ErrTimeout = errors.New("MODEL_TIMEOUT")
	// ErrRefused is a request the model refused to answer.
	ErrRefused = errors.New("MODEL_REFUSED")
	// ErrTruncated is an answer cut short by the maximum output tokens of its request.
	ErrTruncated = errors.New("MODEL_TRUNCATED")
	// ErrPromptTooLong is a request over what the model reads at once: sent again as it is, it
	// fails again, and only a shorter prompt passes.
	ErrPromptTooLong = errors.New("MODEL_PROMPT_TOO_LONG")
)

// Model completes requests with one model of one provider. It is safe for concurrent use.
type Model interface {
	// Complete sends req and returns the answer. It fails with ErrInvalidRequest, before sending
	// anything, for a request Validate refuses; with ErrTimeout when the timeout of req passes; with
	// the error of ctx when ctx ends first; otherwise with ErrUnavailable,
	// ErrCredentialsUnavailable, ErrRefused, ErrTruncated, ErrPromptTooLong or ErrFailed.
	Complete(ctx context.Context, req Request) (Response, error)
}

// Request is one completion: the instructions, the text to work on, and the bounds of the answer.
type Request struct {
	// System holds the instructions of the model.
	System string
	// Prompt is the text the model works on.
	Prompt string
	// MaxOutputTokens bounds the answer, thinking included; zero leaves it to the provider.
	MaxOutputTokens int
	// Schema is the JSON schema of the answer, a JSON object; nil asks for free text.
	Schema json.RawMessage
	// Effort is how hard the model thinks; empty is the default of the role of the model
	// (DefaultEffort).
	Effort Effort
	// Timeout bounds the call; zero is DefaultTimeout.
	Timeout time.Duration
	// Person is the person whose work the request does: it runs with the credentials that person
	// gave the server for the agent of the provider when they gave some, and never with the
	// server's own then. Zero is the work of no person, which runs with the server's own.
	Person int64
}

// Validate returns ErrInvalidRequest when r cannot be sent: it has no prompt, a negative bound, a
// schema that is not a JSON object, an effort that is none of Efforts, or a negative person.
func (r Request) Validate() error {
	switch {
	case r.Effort != "" && !slices.Contains(Efforts(), r.Effort):
		return fmt.Errorf("%w: the effort %q is none of %s", ErrInvalidRequest, r.Effort, effortList())
	case strings.TrimSpace(r.Prompt) == "":
		return fmt.Errorf("%w: the prompt is empty", ErrInvalidRequest)
	case r.MaxOutputTokens < 0:
		return fmt.Errorf("%w: the maximum output tokens is negative", ErrInvalidRequest)
	case r.Timeout < 0:
		return fmt.Errorf("%w: the timeout is negative", ErrInvalidRequest)
	case r.Schema != nil && !isObject(r.Schema):
		return fmt.Errorf("%w: the schema is not a JSON object", ErrInvalidRequest)
	case r.Person < 0:
		return fmt.Errorf("%w: the person is negative", ErrInvalidRequest)
	}
	return nil
}

// CallTimeout is how long the call of r may take: its timeout, or DefaultTimeout.
func (r Request) CallTimeout() time.Duration {
	if r.Timeout == 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

// Response is the answer of a model.
type Response struct {
	// Text is the answer: free text, or the JSON value that follows the schema of the request.
	Text string
	// Usage is what the call consumed.
	Usage Usage
}

// Usage counts the tokens of a call.
type Usage struct {
	// InputTokens are the tokens of the request the provider read without its cache.
	InputTokens int
	// OutputTokens are the tokens of the answer, thinking included.
	OutputTokens int
	// CacheReadTokens are the tokens of the request the provider read from its cache.
	CacheReadTokens int
	// CacheWriteTokens are the tokens of the request the provider wrote to its cache.
	CacheWriteTokens int
}

// effortList names the efforts, from the least to the most.
func effortList() string {
	names := make([]string, 0, len(Efforts()))
	for _, effort := range Efforts() {
		names = append(names, string(effort))
	}
	return strings.Join(names, ", ")
}

func isObject(raw json.RawMessage) bool {
	return json.Valid(raw) && bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}
