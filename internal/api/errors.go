package api

import (
	"errors"
	"net/http"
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
	InvalidArgument:  http.StatusBadRequest,
	Unauthenticated:  http.StatusUnauthorized,
	PairingRefused:   http.StatusUnauthorized,
	NotFound:         http.StatusNotFound,
	MethodNotAllowed: http.StatusMethodNotAllowed,
	NetworkOff:       http.StatusConflict,
	PublicURLMissing: http.StatusConflict,
	PayloadTooLarge:  http.StatusRequestEntityTooLarge,
	RateLimited:      http.StatusTooManyRequests,
	Internal:         http.StatusInternalServerError,
	Unavailable:      http.StatusServiceUnavailable,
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
