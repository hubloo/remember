package api

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// Code is a stable code of the API: the code of an Error, which tells the status of its answer.
type Code string

// The codes of the API and the status each answers with, as docs/api.md lists them.
const (
	// InvalidArgument answers a request that is not valid as it is; its sentence says why.
	InvalidArgument Code = "INVALID_ARGUMENT"
	// Unauthenticated answers a request of no one the server knows.
	Unauthenticated Code = "UNAUTHENTICATED"
	// PairingRefused answers a join refused, whatever the reason.
	PairingRefused Code = "PAIRING_REFUSED"
	// NotFound answers a route, a record, a recall, a person or a machine the server does not know.
	NotFound Code = "NOT_FOUND"
	// MethodNotAllowed answers a method its route does not serve.
	MethodNotAllowed Code = "METHOD_NOT_ALLOWED"
	// NetworkOff answers a pairing code asked while the network of the server is off.
	NetworkOff Code = "NETWORK_OFF"
	// PublicURLMissing answers a pairing code asked while the server has no public URL.
	PublicURLMissing Code = "PUBLIC_URL_MISSING"
	// BaseURLRefused answers credentials whose base URL leads to the networks of the server.
	BaseURLRefused Code = "BASE_URL_REFUSED"
	// BaseURLUnresolved answers credentials whose base URL names a host the server cannot resolve
	// within a few seconds, which may resolve later.
	BaseURLUnresolved Code = "BASE_URL_UNRESOLVED"
	// PayloadTooLarge answers a request over the limits of its route.
	PayloadTooLarge Code = "PAYLOAD_TOO_LARGE"
	// RateLimited answers a join of a client that asked too many.
	RateLimited Code = "RATE_LIMITED"
	// Internal answers a problem of the server, logged without what the request held.
	Internal Code = "INTERNAL"
	// Unavailable answers a request whose transport could not tell who it comes from for now.
	Unavailable Code = "UNAVAILABLE"
)

// statuses are the HTTP statuses of the codes.
var statuses = map[Code]int{
	InvalidArgument:   http.StatusBadRequest,
	Unauthenticated:   http.StatusUnauthorized,
	PairingRefused:    http.StatusUnauthorized,
	NotFound:          http.StatusNotFound,
	MethodNotAllowed:  http.StatusMethodNotAllowed,
	NetworkOff:        http.StatusConflict,
	PublicURLMissing:  http.StatusConflict,
	BaseURLRefused:    http.StatusBadRequest,
	BaseURLUnresolved: http.StatusBadRequest,
	PayloadTooLarge:   http.StatusRequestEntityTooLarge,
	RateLimited:       http.StatusTooManyRequests,
	Internal:          http.StatusInternalServerError,
	Unavailable:       http.StatusServiceUnavailable,
}

// sentences are the sentences of the codes, for an error that says nothing more.
var sentences = map[Code]string{
	InvalidArgument:   "the request is not valid",
	Unauthenticated:   "the request comes from no one the server knows",
	PairingRefused:    "the pairing is refused",
	NotFound:          "not found",
	MethodNotAllowed:  "the route does not serve this method",
	NetworkOff:        "the network of the server is off",
	PublicURLMissing:  "the server has no public url",
	BaseURLRefused:    "the base url leads to the networks of the server",
	BaseURLUnresolved: "the host of the base url does not resolve",
	PayloadTooLarge:   "the request is over the limits of its route",
	RateLimited:       "too many requests: try again later",
	Internal:          "the server failed to answer",
	Unavailable:       "the server cannot tell who the request comes from for now: try again later",
}

// Status returns the HTTP status of the answers of c: 500 for a code the API does not know.
func (c Code) Status() int {
	if status, ok := statuses[c]; ok {
		return status
	}
	return http.StatusInternalServerError
}

var (
	// ErrInvalidArgument is returned for a request that is not valid as it is: a body or a field
	// that does not read. A route may return it too, wrapped in the sentence that says why.
	ErrInvalidArgument = errors.New(string(InvalidArgument))
	// ErrPayloadTooLarge is returned for a request over the limits of its route. A route may return
	// it too, for a limit it checks itself.
	ErrPayloadTooLarge = errors.New(string(PayloadTooLarge))
)

// own are the codes of the sentinels of the API itself.
var own = []ErrorCode{
	{Err: ErrInvalidArgument, Code: InvalidArgument},
	{Err: ErrPayloadTooLarge, Code: PayloadTooLarge},
}

// ErrorCode gives the code of the API a sentinel error of a domain stands for. Each domain gives
// the API its own, so that the API answers them without knowing the domain.
type ErrorCode struct {
	// Err is the sentinel, found in the error a route returns with errors.Is.
	Err error
	// Code is the code of the answer, which tells its status.
	Code Code
	// Message is the sentence of the answer. Empty, it is the text of the error the route returned
	// without the text of its sentinel, wherever it is: the words of the domain, which say why and
	// never hold what a session holds; the sentence of the code when they say nothing more.
	Message string
}

// KindError is the error of a route whose request names, by an id, a record of the person of
// another kind than the route takes there: its answer carries the code and the sentence of Err, and
// names Kind (Error.kind), so that the caller can tell the person what the id names.
type KindError struct {
	// Kind is the kind of the record the id names.
	Kind rememberv1.Kind
	// Err is the error of the domain, whose sentinel gives the code of the answer.
	Err error
}

func (e *KindError) Error() string { return e.Err.Error() }

// Unwrap returns the error of the domain.
func (e *KindError) Unwrap() error { return e.Err }

// registry finds the code of the errors the routes return, among those the domains gave.
type registry []ErrorCode

// newRegistry returns the registry of codes and of the API's own, or why it refuses them: a
// sentinel missing or that cannot be compared, a code the API does not know, a sentinel given two
// answers.
func newRegistry(codes []ErrorCode) (registry, error) {
	all := append(append(registry{}, own...), codes...)
	for i, c := range all {
		switch {
		case c.Err == nil:
			return nil, fmt.Errorf("an error code %s without its sentinel", c.Code)
		case !reflect.TypeOf(c.Err).Comparable():
			return nil, fmt.Errorf("the sentinel %q cannot be compared", c.Err.Error())
		case statuses[c.Code] == 0:
			return nil, fmt.Errorf("the sentinel %q has the code %q, which the API does not know", c.Err.Error(), c.Code)
		}
		for _, before := range all[:i] {
			if errors.Is(before.Err, c.Err) && (before.Code != c.Code || before.Message != c.Message) {
				return nil, fmt.Errorf("the sentinel %q is given two answers, %s and %s", c.Err.Error(), before.Code, c.Code)
			}
		}
	}
	return all, nil
}

// find returns the code of err: that of the first sentinel its chain holds, outermost first, so that
// a domain that wraps the error of another answers with its own.
func (r registry) find(err error) (ErrorCode, bool) {
	queue := []error{err}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		for _, c := range r {
			if is(e, c.Err) {
				return c, true
			}
		}
		switch u := e.(type) { //nolint:errorlint // walks the chain itself, one level at a time
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				queue = append(queue, next)
			}
		case interface{ Unwrap() []error }:
			for _, next := range u.Unwrap() {
				if next != nil {
					queue = append(queue, next)
				}
			}
		}
	}
	return ErrorCode{}, false
}

// is tells whether err is target itself, as errors.Is does on one level of a chain. newRegistry
// refused the targets that cannot be compared.
func is(err, target error) bool {
	if err == target { //nolint:errorlint // one level of the chain, which find walks
		return true
	}
	if x, ok := err.(interface{ Is(error) bool }); ok { //nolint:errorlint // see above
		return x.Is(target)
	}
	return false
}

// sentence returns the sentence of the answer to err, which c found.
func (c ErrorCode) sentence(err error) string {
	if c.Message != "" {
		return c.Message
	}
	text, code := err.Error(), c.Err.Error()
	text = strings.TrimSuffix(text, ": "+code)
	// The words before the code say where, those after it why: records[3]: the record has no text.
	text = strings.Replace(text, code+": ", "", 1)
	if text == "" || text == code {
		return sentences[c.Code]
	}
	return strings.ToValidUTF8(text, string(utf8.RuneError))
}
