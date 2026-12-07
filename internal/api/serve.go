package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

const (
	// adminPrefix starts the paths of the administration, served on the socket alone.
	adminPrefix = "/v1/admin/"
	// joinPath is the path of the join, served on the network alone, to the machines joining.
	joinPath = "/v1/join"
)

// statusClientClosedRequest is the status of a request whose caller left before its answer, as
// nginx logs it: nobody reads it, but the log of the request tells it apart from a failure.
const statusClientClosedRequest = 499

// handlers are the handlers of the listeners of the server.
type handlers struct {
	// socket serves every route but the join, for the server's own account.
	socket http.Handler
	// network serves every route but those of the administration, for the paired machines.
	network http.Handler
	// join serves the join alone, for the machines joining; nil without a join route.
	join http.Handler
	// refuse answers a request no handler of a listener may serve.
	refuse func(w http.ResponseWriter, r *http.Request, reason error)
}

// server serves the routes of the API.
type server struct {
	enc    encoder
	errors registry
	joins  *limiter
	log    zerolog.Logger
}

// newHandlers returns the handlers of the listeners serving routes, which answer the errors of
// codes with their code; the joins are limited on the clock now. It refuses a route that cannot be
// served, or served twice.
func newHandlers(routes []Route, codes []ErrorCode, log zerolog.Logger, now func() time.Time) (handlers, error) {
	errs, err := newRegistry(codes)
	if err != nil {
		return handlers{}, err
	}
	s := &server{enc: encoder{log: log}, errors: errs, joins: newLimiter(joinLimit, joinWindow, now), log: log}
	var socket, network, join []entry
	seen := map[string]bool{}
	for _, route := range routes {
		if err := route.check(); err != nil {
			return handlers{}, err
		}
		if seen[route.pattern()] {
			return handlers{}, fmt.Errorf("the route %s is given twice", route.pattern())
		}
		seen[route.pattern()] = true
		switch {
		case strings.HasPrefix(route.Path, adminPrefix):
			socket = append(socket, entry{route, s.route(route, member)})
		case route.Path == joinPath:
			// A paired machine that asks to join is refused as any join is.
			joined := s.limited(s.route(route, joining))
			network = append(network, entry{route, joined})
			join = append(join, entry{route, joined})
		default:
			served := s.route(route, member)
			socket = append(socket, entry{route, served})
			network = append(network, entry{route, served})
		}
	}
	h := handlers{refuse: s.refuse}
	if h.socket, err = s.mux(socket, s.notFound); err != nil {
		return handlers{}, err
	}
	if h.network, err = s.mux(network, s.notFound); err != nil {
		return handlers{}, err
	}
	if len(join) > 0 {
		// A machine joining reaches the join alone: anything else is refused as the request of
		// an unknown machine.
		if h.join, err = s.mux(join, s.unknown); err != nil {
			return handlers{}, err
		}
	}
	return h, nil
}

// entry is a route and its handler on a listener.
type entry struct {
	route   Route
	handler http.Handler
}

// mux returns the handler of entries, which answers a request no route serves with other.
func (s *server) mux(entries []entry, other http.HandlerFunc) (_ http.Handler, err error) {
	byPath := map[string]map[string]http.Handler{}
	for _, e := range entries {
		if byPath[e.route.Path] == nil {
			byPath[e.route.Path] = map[string]http.Handler{}
		}
		byPath[e.route.Path][e.route.Method] = e.handler
	}
	mux := http.NewServeMux()
	// ServeMux panics on two paths it cannot order, which the routes of the schema never are.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("serve the routes: %v", p)
		}
	}()
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		mux.Handle(path, s.methods(byPath[path]))
	}
	mux.Handle("/", other)
	return mux, nil
}

// methods returns the handler of a path that serves each method with its handler, and refuses
// the others.
func (s *server) methods(byMethod map[string]http.Handler) http.Handler {
	allow := strings.Join(slices.Sorted(maps.Keys(byMethod)), ", ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h, ok := byMethod[r.Method]; ok {
			h.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Allow", allow)
		s.enc.error(w, r, MethodNotAllowed, "")
	})
}

// notFound answers a request no route of its listener serves.
func (s *server) notFound(w http.ResponseWriter, r *http.Request) {
	s.enc.error(w, r, NotFound, "no route serves this path")
}

// unknown answers a request of a machine joining that is not its join.
func (s *server) unknown(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Connection", "close")
	s.enc.error(w, r, Unauthenticated, "")
}

// refuse answers a request no handler of a listener may serve (transport.Listener.Refuse): an
// error of the API that says no more than reason.
func (s *server) refuse(w http.ResponseWriter, r *http.Request, reason error) {
	code := Unauthenticated
	switch {
	case errors.Is(reason, transport.ErrUnavailable):
		code = Unavailable
	case r.URL.Path == joinPath:
		// The transport refuses a machine it does not know while no code waits: its join is refused
		// as one with an unknown code is.
		code = PairingRefused
	}
	s.enc.error(w, r, code, "")
}

// caller returns who a request comes from, or the code that refuses it.
type caller func(ctx context.Context) (transport.Identity, Code)

// member is the caller of every route but the join: a process of the server's own account, or a
// paired machine. Anyone else is refused, whatever the transport let through.
func member(ctx context.Context) (transport.Identity, Code) {
	id, err := transport.IdentityFrom(ctx)
	if err != nil {
		return transport.Identity{}, Unauthenticated
	}
	return id, ""
}

// joining is the caller of the join: a machine joining, with the key it proved it holds.
func joining(ctx context.Context) (transport.Identity, Code) {
	key, err := transport.JoiningKeyFrom(ctx)
	if err != nil {
		return transport.Identity{}, PairingRefused
	}
	return transport.Identity{Kind: transport.KindJoining, Key: key}, ""
}

// route returns the handler of route for the requests of who: it checks the caller, reads the
// request within the bounds of the route, serves it and writes its answer or its error.
func (s *server) route(route Route, who caller) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, refused := who(r.Context())
		if refused != "" {
			w.Header().Set("Connection", "close")
			s.enc.error(w, r, refused, "")
			return
		}
		req := route.request.New().Interface()
		if err := read(w, r, route, req.ProtoReflect()); err != nil {
			s.fail(w, r, err)
			return
		}
		answer, err := route.serve(r.Context(), id, req)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.enc.message(w, r, http.StatusOK, answer)
	})
}

// read reads the request of route from r into req: its body, or its query, then its path, whose
// fields win over the same fields of the body.
func read(w http.ResponseWriter, r *http.Request, route Route, req protoreflect.Message) error {
	if route.hasBody() {
		if err := decode(w, r, req.Interface(), route.MaxBody); err != nil {
			return err
		}
	} else if err := readQuery(r.URL.RawQuery, req); err != nil {
		return err
	}
	for _, name := range wildcards(route.Path) {
		if err := setField(req, name, []string{r.PathValue(name)}); err != nil {
			return err
		}
	}
	return nil
}

// fail answers err, which reading the request or serving it returned: with the code the domains,
// or the API, gave its sentinel, and the kind a KindError names; nothing a caller that left would
// read; INTERNAL otherwise. A problem of the server, INTERNAL or a code of its status, is logged
// with the route and the error, which never holds what a session holds.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if c, ok := s.errors.find(err); ok {
		if c.Code.Status() >= http.StatusInternalServerError {
			s.log.Error().Err(err).Str("method", r.Method).Str("route", r.Pattern).Msg("serve a request")
		}
		answer := &rememberv1.Error{Code: string(c.Code), Message: c.sentence(err)}
		if named, ok := errors.AsType[*KindError](err); ok {
			answer.Kind = named.Kind
		}
		s.enc.message(w, r, c.Code.Status(), answer)
		return
	}
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		s.log.Debug().Err(err).Str("route", r.Pattern).Msg("the caller left before its answer")
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	s.log.Error().Err(err).Str("method", r.Method).Str("route", r.Pattern).Msg("serve a request")
	s.enc.error(w, r, Internal, "")
}

// limited returns next, which refuses the clients that asked too many joins.
func (s *server) limited(next http.Handler) http.Handler {
	retry := strconv.Itoa(int(joinWindow / time.Second))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.joins.allow(r.RemoteAddr) {
			w.Header().Set("Connection", "close")
			w.Header().Set("Retry-After", retry)
			s.enc.error(w, r, RateLimited, "")
			return
		}
		next.ServeHTTP(w, r)
	})
}
