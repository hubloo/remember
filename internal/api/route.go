package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/hubloo/remember/internal/transport"
)

// Handler answers the requests of a route: req, for the caller id, which its transport proved. The
// caller of a route is a process of the server's own account (transport.KindLocal) or a paired
// machine (transport.KindMachine), acting for the person of id.Machine; the caller of the join, a
// machine joining (transport.KindJoining), with the key it proved it holds in id.Key. An error is
// answered with the code the domains gave its sentinel (ErrorCode), INTERNAL otherwise; a nil
// answer is an empty one.
type Handler[Req, Resp proto.Message] func(ctx context.Context, id transport.Identity, req Req) (Resp, error)

// DefaultMaxBody is the most a request holds on a route that does not say (docs/api.md).
const DefaultMaxBody = 64 << 10

// Route is a route of the API: an RPC of proto/remember/v1, which Handle makes and the module of a
// service gives the API.
type Route struct {
	// Method is the method of the route: GET, POST, DELETE.
	Method string
	// Path is the path of the route, in the patterns of net/http, whose wildcards are fields of its
	// request: /v1/recalls/{session_id}/{turn_index}.
	Path string
	// MaxBody is the most a request of the route holds, in bytes.
	MaxBody int64

	request  protoreflect.MessageType
	response protoreflect.MessageDescriptor
	serve    func(ctx context.Context, id transport.Identity, req proto.Message) (proto.Message, error)
}

// Option changes a route that Handle makes.
type Option func(*Route)

// MaxBody bounds the requests of a route at n bytes, rather than DefaultMaxBody.
func MaxBody(n int64) Option {
	return func(r *Route) { r.MaxBody = n }
}

// Handle returns the route of method and path that answers its requests with h. Its request and
// its answer are those of the RPC the schema serves on method and path: the API refuses to start
// otherwise.
func Handle[Req, Resp proto.Message](method, path string, h Handler[Req, Resp], opts ...Option) Route {
	var req Req
	var resp Resp
	route := Route{
		Method: method, Path: path, MaxBody: DefaultMaxBody,
		request: req.ProtoReflect().Type(), response: resp.ProtoReflect().Descriptor(),
		serve: func(ctx context.Context, id transport.Identity, msg proto.Message) (proto.Message, error) {
			answer, err := h(ctx, id, msg.(Req)) //nolint:forcetypeassert // the route makes its requests
			if err != nil {
				return nil, err
			}
			if !answer.ProtoReflect().IsValid() {
				return answer.ProtoReflect().Type().New().Interface(), nil
			}
			return answer, nil
		},
	}
	for _, opt := range opts {
		opt(&route)
	}
	return route
}

// pattern returns the pattern of net/http of the route.
func (r Route) pattern() string {
	return r.Method + " " + r.Path
}

// hasBody tells whether the requests of the route carry their fields in their body, as the schema
// says of a route of its method (body: "*"), rather than in their query.
func (r Route) hasBody() bool {
	return r.Method != http.MethodGet && r.Method != http.MethodDelete
}

// check returns why the route cannot be served, or nil: a method the API does not serve, a body
// bound that is not positive, a wildcard that names no single value of its request, a request or
// an answer that is not those of the RPC the schema serves on its method and path.
func (r Route) check() error {
	if r.serve == nil {
		return errors.New("a route Handle did not make")
	}
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodDelete, http.MethodPut, http.MethodPatch:
	default:
		return fmt.Errorf("the route %s has a method the API does not serve", r.pattern())
	}
	if r.MaxBody <= 0 {
		return fmt.Errorf("the route %s bounds its body at %d bytes", r.pattern(), r.MaxBody)
	}
	request := r.request.Descriptor()
	for _, name := range wildcards(r.Path) {
		path, err := fieldPath(request, name)
		if err != nil || !leaf(path[len(path)-1]) || path[len(path)-1].IsList() {
			return fmt.Errorf("the wildcard %s of the route %s names no single value of %s", name, r.pattern(), request.FullName())
		}
	}
	rpc, err := rpcOf(request)
	if err != nil {
		return fmt.Errorf("the route %s: %w", r.pattern(), err)
	}
	switch method, path := httpRule(rpc); {
	case method == "":
		return fmt.Errorf("the route %s serves %s, which the schema serves on no route", r.pattern(), rpc.FullName())
	case method != r.Method || path != r.Path:
		return fmt.Errorf("the route %s serves %s, which the schema serves on %s %s", r.pattern(), rpc.FullName(), method, path)
	case rpc.Output().FullName() != r.response.FullName():
		return fmt.Errorf("the route %s answers %s, where %s answers %s", r.pattern(), r.response.FullName(), rpc.FullName(), rpc.Output().FullName())
	}
	return nil
}

// rpcOf returns the RPC of the schema whose request is md.
func rpcOf(md protoreflect.MessageDescriptor) (protoreflect.MethodDescriptor, error) {
	var found protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage(md.ParentFile().Package(), func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			methods := file.Services().Get(i).Methods()
			for j := range methods.Len() {
				if methods.Get(j).Input().FullName() == md.FullName() {
					found = methods.Get(j)
					return false
				}
			}
		}
		return true
	})
	if found == nil {
		return nil, fmt.Errorf("%s is the request of no RPC of the schema", md.FullName())
	}
	return found, nil
}

// httpRule returns the method and the path of the HTTP rule of rpc; empty for an RPC without one.
func httpRule(rpc protoreflect.MethodDescriptor) (method, path string) {
	rule, _ := proto.GetExtension(rpc.Options(), annotations.E_Http).(*annotations.HttpRule)
	switch pattern := rule.GetPattern().(type) {
	case *annotations.HttpRule_Get:
		return http.MethodGet, pattern.Get
	case *annotations.HttpRule_Post:
		return http.MethodPost, pattern.Post
	case *annotations.HttpRule_Delete:
		return http.MethodDelete, pattern.Delete
	case *annotations.HttpRule_Put:
		return http.MethodPut, pattern.Put
	case *annotations.HttpRule_Patch:
		return http.MethodPatch, pattern.Patch
	}
	return "", ""
}

// wildcards returns the names of the wildcards of path: {session_id}, {path...}.
func wildcards(path string) []string {
	var names []string
	for segment := range strings.SplitSeq(path, "/") {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			name := strings.TrimSuffix(strings.Trim(segment, "{}"), "...")
			if name != "$" {
				names = append(names, name)
			}
		}
	}
	return names
}
