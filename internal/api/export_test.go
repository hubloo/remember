package api

import (
	"net/http"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Registry finds the code of the errors of the routes.
type Registry = registry

// NewRegistry returns the registry of codes and of the API's own.
func NewRegistry(codes []ErrorCode) (Registry, error) {
	return newRegistry(codes)
}

// Find returns the code and the sentence of the answer to err, found false when no sentinel of its
// chain has a code.
func (r Registry) Find(err error) (code Code, sentence string, found bool) {
	c, ok := r.find(err)
	if !ok {
		return "", "", false
	}
	return c.Code, c.sentence(err), true
}

// WriteMessage writes msg with status as the routes answer, logging to log what fails.
func WriteMessage(w http.ResponseWriter, r *http.Request, status int, msg proto.Message, log zerolog.Logger) {
	encoder{log: log}.message(w, r, status, msg)
}

// WriteError writes the Error of code as the routes answer.
func WriteError(w http.ResponseWriter, r *http.Request, code Code, message string) {
	encoder{log: zerolog.Nop()}.error(w, r, code, message)
}

// Decode reads the body of r into msg, limit bytes at most.
var Decode = decode

// SetField sets the field name of msg to values, as a path or a query does.
func SetField(msg protoreflect.Message, name string, values []string) error {
	return setField(msg, name, values)
}

// ErrUnknownField is returned by SetField for a name that is no field.
var ErrUnknownField = errUnknownField

// ReadQuery sets the fields of msg a query names.
var ReadQuery = readQuery

// Mux returns the handler serving each path with a handler that answers 204, or why it cannot.
func Mux(paths ...string) (http.Handler, error) {
	s := &server{enc: encoder{log: zerolog.Nop()}}
	var entries []entry
	for _, path := range paths {
		entries = append(entries, entry{
			route:   Route{Method: http.MethodGet, Path: path},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		})
	}
	return s.mux(entries, s.notFound)
}
