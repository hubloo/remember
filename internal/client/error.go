package client

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// maxMessage bounds the sentence of an Error, in runes: an error goes to a log or a terminal.
const maxMessage = 300

// codes are the sentinels of the codes the server answers.
var codes = map[string]error{
	ErrInvalidArgument.Error():   ErrInvalidArgument,
	ErrUnauthenticated.Error():   ErrUnauthenticated,
	ErrPairingRefused.Error():    ErrPairingRefused,
	ErrNotFound.Error():          ErrNotFound,
	ErrMethodNotAllowed.Error():  ErrMethodNotAllowed,
	ErrNetworkOff.Error():        ErrNetworkOff,
	ErrPublicURLMissing.Error():  ErrPublicURLMissing,
	ErrBaseURLRefused.Error():    ErrBaseURLRefused,
	ErrBaseURLUnresolved.Error(): ErrBaseURLUnresolved,
	ErrPayloadTooLarge.Error():   ErrPayloadTooLarge,
	ErrRateLimited.Error():       ErrRateLimited,
	ErrInternal.Error():          ErrInternal,
	ErrUnavailable.Error():       ErrUnavailable,
}

// statuses are the codes of the statuses an answer without an Error stands for, such as the refusal
// of a transport, which answers before any route.
var statuses = map[int]error{
	http.StatusBadRequest:            ErrInvalidArgument,
	http.StatusUnauthorized:          ErrUnauthenticated,
	http.StatusNotFound:              ErrNotFound,
	http.StatusMethodNotAllowed:      ErrMethodNotAllowed,
	http.StatusRequestEntityTooLarge: ErrPayloadTooLarge,
	http.StatusTooManyRequests:       ErrRateLimited,
	http.StatusInternalServerError:   ErrInternal,
	http.StatusServiceUnavailable:    ErrUnavailable,
}

// Error is an answer of the server that is not a success: its status and the Error it carried. It
// wraps the sentinel of its code, so that errors.Is tells ErrNotFound from ErrPayloadTooLarge; a
// code the client does not know, from a newer server, wraps none.
type Error struct {
	// Status is the HTTP status of the answer.
	Status int
	// Code is the stable code of the error, such as NOT_FOUND: the one of the status when the
	// answer carried none.
	Code string
	// Message is the sentence of the server, which never holds what a session holds, a key, a
	// token nor a pairing code.
	Message string
	// Kind is the kind of the record of the person an id of the request names, when the server
	// answered that its route takes another kind there; KIND_UNSPECIFIED otherwise.
	Kind rememberv1.Kind
}

// newError returns the Error of an answer of status that carried code and message, either of which
// may be empty.
func newError(status int, code, message string) *Error {
	if code == "" {
		if sentinel, ok := statuses[status]; ok {
			code = sentinel.Error()
		} else {
			code = fmt.Sprintf("HTTP_%d", status)
		}
	}
	return &Error{Status: status, Code: code, Message: clip(message)}
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s (%d)", e.Code, e.Status)
	}
	return fmt.Sprintf("%s (%d): %s", e.Code, e.Status, e.Message)
}

// Unwrap returns the sentinel of the code, nil for a code the client does not know.
func (e *Error) Unwrap() error {
	return codes[e.Code]
}

// clip keeps a sentence of the server to one line of maxMessage runes at most, of printable
// characters alone: a control or a format character, which could rewrite what a terminal shows, is
// a space.
func clip(s string) string {
	s = strings.Join(strings.Fields(strings.Map(printable, s)), " ")
	if utf8.RuneCountInString(s) <= maxMessage {
		return s
	}
	return string([]rune(s)[:maxMessage-1]) + "…"
}

// printable is r, or a space for a character that is not printable.
func printable(r rune) rune {
	if unicode.IsPrint(r) {
		return r
	}
	return ' '
}
