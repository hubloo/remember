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

// DefaultTimeout bounds a request that sets no timeout of its own: a call that hangs must not hold
// the work that waits for it.
const DefaultTimeout = 2 * time.Minute

var (
	// ErrInvalidRequest is a request that cannot be sent; nothing reached the provider.
	ErrInvalidRequest = errors.New("MODEL_INVALID_REQUEST")
	// ErrUnavailable is a provider that cannot answer until someone acts on the server or the
	// network comes back: its program is missing or too old, it is not logged in, it refuses the
	// key, it does not know the model, its API cannot be reached (a connection refused, a name that
	// does not resolve, a proxy that refuses, a certificate not trusted). The request is not at
	// fault: the work that made it may wait and send it again.
	ErrUnavailable = errors.New("MODEL_UNAVAILABLE")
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
	// the error of ctx when ctx ends first; otherwise with ErrUnavailable, ErrRefused, ErrTruncated,
	// ErrPromptTooLong or ErrFailed.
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
	// Timeout bounds the call; zero is DefaultTimeout.
	Timeout time.Duration
}

// Validate returns ErrInvalidRequest when r cannot be sent: it has no prompt, a negative bound, or
// a schema that is not a JSON object.
func (r Request) Validate() error {
	switch {
	case strings.TrimSpace(r.Prompt) == "":
		return fmt.Errorf("%w: the prompt is empty", ErrInvalidRequest)
	case r.MaxOutputTokens < 0:
		return fmt.Errorf("%w: the maximum output tokens is negative", ErrInvalidRequest)
	case r.Timeout < 0:
		return fmt.Errorf("%w: the timeout is negative", ErrInvalidRequest)
	case r.Schema != nil && !isObject(r.Schema):
		return fmt.Errorf("%w: the schema is not a JSON object", ErrInvalidRequest)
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

func isObject(raw json.RawMessage) bool {
	return json.Valid(raw) && bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}
