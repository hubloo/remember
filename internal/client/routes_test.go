package client_test

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// asked is a request as the server read it.
type asked struct {
	method      string
	path        string
	query       string
	contentType string
	accept      string
	body        []byte
}

// recorder serves the version, and answers every other request with answer, keeping what it was
// asked.
type recorder struct {
	mu     sync.Mutex
	asked  []asked
	status int
	answer proto.Message
}

func (rec *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/version" {
		version(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	rec.mu.Lock()
	rec.asked = append(rec.asked, asked{
		method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery,
		contentType: r.Header.Get("Content-Type"), accept: r.Header.Get("Accept"), body: body,
	})
	status, answer := rec.status, rec.answer
	rec.mu.Unlock()
	writeMessage(w, r, cmp.Or(status, http.StatusOK), answer)
}

// last returns the one request the recorder was asked.
func (rec *recorder) last(t *testing.T) asked {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	require.Len(t, rec.asked, 1)
	return rec.asked[0]
}

var (
	at      = timestamppb.New(time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC))
	goRef   = &rememberv1.ProjectRef{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	turnKey = &rememberv1.TurnKey{SessionId: "s-1", TurnIndex: 3}
)

// aRoute is a route as a test calls it, what the server should read, and what it answers.
type aRoute struct {
	name   string
	call   func(ctx context.Context, c client.Client, a client.Admin) (proto.Message, error)
	method string
	path   string
	query  string
	// request is the body the server reads; nil for a route without one.
	request proto.Message
	// fields is the request the server reads from the path and the query of a route without a
	// body.
	fields proto.Message
	answer proto.Message
}

func routes() []aRoute {
	turns := &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{{
		Agent: "claude-code", SessionId: "s-1", TurnIndex: 3, Project: goRef, StartedAt: at, EndedAt: at,
		UserMessage: "run the tests", Actions: []*rememberv1.Action{{Tool: "Bash", Input: "go test ./...", Output: "ok", Failed: false}},
		Answer: "they pass", FilesTouched: []string{"main.go"},
	}}}
	end := &rememberv1.EndSessionRequest{
		SessionId: "s-1/b", Agent: "claude-code", Project: goRef,
		Reason: rememberv1.SessionEndReason_SESSION_END_REASON_EXITED, TurnCount: 4,
	}
	recall := &rememberv1.StartRecallRequest{
		Agent: "claude-code", SessionId: "s-1", TurnIndex: 3, Project: goRef, Message: "fix the queue",
		PreviousMessage: "done", SessionSoFar: []string{"look at the queue"},
	}
	search := &rememberv1.SearchRequest{Project: goRef, Query: "queue", Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: "go"}
	get := &rememberv1.GetRequest{Ids: []uint64{88123, 91002}}
	remember := &rememberv1.RememberRequest{Project: goRef, Statement: "The tests run with go test.", Why: "It is the tool.", Replaces: 12}
	forget := &rememberv1.ForgetRequest{Id: 88123}
	credentials := &rememberv1.SetCredentialsRequest{Type: "claude-code", Key: "sk-example", BaseUrl: "https://gateway.example.com"}
	pairing := &rememberv1.CreatePairingRequest{Person: "ada"}
	restore := &rememberv1.RestoreRequest{Person: "ada", Records: []*rememberv1.RestoredRecord{{
		Ref: "a", Kind: rememberv1.Kind_KIND_FACT, Project: goRef, Level: rememberv1.Level_LEVEL_PROJECT,
		CreatedAt: at, Text: "The tests run with go test.", Nature: rememberv1.FactNature_FACT_NATURE_POINTER,
	}}}
	return []aRoute{
		{
			name: "GetVersion",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.GetVersion(ctx, &rememberv1.GetVersionRequest{})
			},
			method: http.MethodGet, path: "/v1/version",
			answer: &rememberv1.GetVersionResponse{Version: "1.2.3", ApiVersions: []string{"v1"}},
		},
		{
			name: "SubmitTurns",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.SubmitTurns(ctx, turns)
			},
			method: http.MethodPost, path: "/v1/turns", request: turns,
			answer: &rememberv1.SubmitTurnsResponse{
				Accepted: []*rememberv1.TurnKey{turnKey},
				Refused:  []*rememberv1.RefusedTurn{{Turn: &rememberv1.TurnKey{SessionId: "s-1", TurnIndex: 4}, Code: "PAYLOAD_TOO_LARGE"}},
			},
		},
		{
			name: "EndSession",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.EndSession(ctx, end)
			},
			method: http.MethodPost, path: "/v1/sessions/s-1%2Fb/end", request: end,
			answer: &rememberv1.EndSessionResponse{},
		},
		{
			name: "StartRecall",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.StartRecall(ctx, recall)
			},
			method: http.MethodPost, path: "/v1/recalls", request: recall,
			answer: &rememberv1.StartRecallResponse{},
		},
		{
			name: "GetRecall",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.GetRecall(ctx, &rememberv1.GetRecallRequest{SessionId: "s 1", TurnIndex: 3})
			},
			method: http.MethodGet, path: "/v1/recalls/s%201/3", fields: &rememberv1.GetRecallRequest{SessionId: "s 1", TurnIndex: 3},
			answer: &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY, Items: []*rememberv1.RecallItem{{
				Id: 91002, Kind: rememberv1.Kind_KIND_JOURNAL_ENTRY, CreatedAt: at, FirstLine: "Scopes come from the folders.", Takeaway: "Do not hand-write scopes.",
			}}},
		},
		{
			name: "GetRecap",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.GetRecap(ctx, &rememberv1.GetRecapRequest{Project: goRef})
			},
			method: http.MethodGet, path: "/v1/recap",
			query:  "project.key=github.com%2Fgolang%2Fgo&project.name=go&project.organization=github.com%2Fgolang",
			fields: &rememberv1.GetRecapRequest{Project: goRef},
			answer: &rememberv1.GetRecapResponse{Text: "# Memory (Remember)\n", BuiltAt: at},
		},
		{
			name: "GetRecap of no project",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.GetRecap(ctx, &rememberv1.GetRecapRequest{})
			},
			method: http.MethodGet, path: "/v1/recap", fields: &rememberv1.GetRecapRequest{},
			answer: &rememberv1.GetRecapResponse{BuiltAt: at},
		},
		{
			name: "Search",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.Search(ctx, search)
			},
			method: http.MethodPost, path: "/v1/search", request: search,
			answer: &rememberv1.SearchResponse{Results: []*rememberv1.SearchResult{{
				Id: 88123, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_PROJECT, Project: goRef, CreatedAt: at, Line: "The queue is a file.",
			}}},
		},
		{
			name: "Get",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.Get(ctx, get)
			},
			method: http.MethodPost, path: "/v1/get", request: get,
			answer: &rememberv1.GetResponse{
				Records: []*rememberv1.Record{{
					Id: 88123, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_PROJECT, Project: goRef, CreatedAt: at,
					Text: "The queue is a file.", State: rememberv1.FactState_FACT_STATE_REPLACED, ReplacedBy: 91003,
				}},
				NotFound: []uint64{91002},
			},
		},
		{
			name: "Remember",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.Remember(ctx, remember)
			},
			method: http.MethodPost, path: "/v1/remember", request: remember,
			answer: &rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED, Id: 95001, ReplacedId: 12},
		},
		{
			name: "Forget",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.Forget(ctx, forget)
			},
			method: http.MethodPost, path: "/v1/forget", request: forget,
			answer: &rememberv1.ForgetResponse{Forgotten: 88123, Rewritten: []uint64{91002}},
		},
		{
			name: "ListProjects",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.ListProjects(ctx, &rememberv1.ListProjectsRequest{})
			},
			method: http.MethodGet, path: "/v1/projects", fields: &rememberv1.ListProjectsRequest{},
			answer: &rememberv1.ListProjectsResponse{Projects: []*rememberv1.ProjectRef{
				{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"},
				{Key: "folder:notes", Name: "notes"},
			}},
		},
		{
			name: "SetCredentials",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.SetCredentials(ctx, credentials)
			},
			method: http.MethodPut, path: "/v1/credentials/claude-code", request: credentials,
			answer: &rememberv1.SetCredentialsResponse{Changed: true},
		},
		{
			name: "RemoveCredentials",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.RemoveCredentials(ctx, &rememberv1.RemoveCredentialsRequest{Type: "claude-code"})
			},
			method: http.MethodDelete, path: "/v1/credentials/claude-code", fields: &rememberv1.RemoveCredentialsRequest{Type: "claude-code"},
			answer: &rememberv1.RemoveCredentialsResponse{Changed: true},
		},
		{
			name: "ListCredentials",
			call: func(ctx context.Context, c client.Client, _ client.Admin) (proto.Message, error) {
				return c.ListCredentials(ctx, &rememberv1.ListCredentialsRequest{})
			},
			method: http.MethodGet, path: "/v1/credentials", fields: &rememberv1.ListCredentialsRequest{},
			answer: &rememberv1.ListCredentialsResponse{Credentials: []*rememberv1.CredentialsStatus{
				{Type: "claude-code", Own: true, Since: at, FailedAt: at, Failure: "REFUSED", BaseUrlHost: "gateway.example.com"},
			}},
		},
		{
			name: "CreatePairing",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.CreatePairing(ctx, pairing)
			},
			method: http.MethodPost, path: "/v1/admin/pairings", request: pairing,
			answer: &rememberv1.CreatePairingResponse{Code: "remember1:AAAA", ExpiresAt: at},
		},
		{
			name: "ListPeople",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.ListPeople(ctx, &rememberv1.ListPeopleRequest{})
			},
			method: http.MethodGet, path: "/v1/admin/people", fields: &rememberv1.ListPeopleRequest{},
			answer: &rememberv1.ListPeopleResponse{People: []*rememberv1.AdminPerson{{
				Person:   &rememberv1.Person{Id: 1, Name: "ada"},
				Machines: []*rememberv1.Machine{{Id: 2, Name: "laptop", KeyId: "abc", JoinedAt: at, LastSeenAt: at}},
			}}},
		},
		{
			name: "RemoveMachine",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.RemoveMachine(ctx, &rememberv1.RemoveMachineRequest{MachineId: 7})
			},
			method: http.MethodDelete, path: "/v1/admin/machines/7", fields: &rememberv1.RemoveMachineRequest{MachineId: 7},
			answer: &rememberv1.RemoveMachineResponse{},
		},
		{
			name: "GetStatus",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.GetStatus(ctx, &rememberv1.GetStatusRequest{})
			},
			method: http.MethodGet, path: "/v1/admin/status", fields: &rememberv1.GetStatusRequest{},
			answer: &rememberv1.GetStatusResponse{Embedder: &rememberv1.EmbedderStatus{
				Model: "bge-m3", Downloads: []*rememberv1.Download{{Path: "bge-m3/model.onnx", DoneBytes: 10, TotalBytes: 20}},
			}},
		},
		{
			name: "Restore",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.Restore(ctx, restore)
			},
			method: http.MethodPost, path: "/v1/admin/restore", request: restore,
			answer: &rememberv1.RestoreResponse{Ids: []uint64{95002}},
		},
		{
			name: "GetVersion of the administration",
			call: func(ctx context.Context, _ client.Client, a client.Admin) (proto.Message, error) {
				return a.GetVersion(ctx, &rememberv1.GetVersionRequest{})
			},
			method: http.MethodGet, path: "/v1/version",
			answer: &rememberv1.GetVersionResponse{Version: "1.2.3", ApiVersions: []string{"v1"}},
		},
	}
}

// codecs are the encodings a client speaks, and the options that choose them.
var codecs = map[string]struct {
	mediaType string
	options   []client.Option
}{
	"json":     {mediaType: jsonType},
	"protobuf": {mediaType: protobufType, options: []client.Option{client.WithProtobuf()}},
}

func TestEveryRouteSendsItsRequestAndReadsItsAnswer(t *testing.T) {
	for codecName, codec := range codecs {
		for _, route := range routes() {
			t.Run(codecName+"/"+route.name, func(t *testing.T) {
				home := newHome(t)
				rec := &recorder{answer: route.answer}
				if route.path == "/v1/version" {
					// The version is served apart: the recorder sees no request.
					rec = &recorder{}
				}
				serveSocket(t, home, rec)
				c, err := client.New(home, machineKeys(home), codec.options...)
				require.NoError(t, err)

				got, err := route.call(t.Context(), c, newAdmin(t, home, codec.options...))

				require.NoError(t, err)
				assertMessage(t, route.answer, got)
				if route.path == "/v1/version" {
					return
				}
				req := rec.last(t)
				assert.Equal(t, route.method, req.method)
				assert.Equal(t, route.path, req.path)
				assert.Equal(t, route.query, req.query)
				assert.Equal(t, codec.mediaType, req.accept)
				if route.request == nil {
					assert.Empty(t, req.body)
					assert.Empty(t, req.contentType)
					return
				}
				assert.Equal(t, codec.mediaType, req.contentType)
				sent := route.request.ProtoReflect().New().Interface()
				require.NoError(t, decodeMessage(req.contentType, req.body, sent))
				assertMessage(t, route.request, sent)
			})
		}
	}
}

func TestTheTypeOfCredentialsIsEscapedInThePath(t *testing.T) {
	home := newHome(t)
	rec := &recorder{}
	serveSocket(t, home, rec)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, setErr := c.SetCredentials(t.Context(), &rememberv1.SetCredentialsRequest{Type: "claude code/x", Key: "sk-example"})
	_, removeErr := c.RemoveCredentials(t.Context(), &rememberv1.RemoveCredentialsRequest{Type: "claude code/x"})

	require.NoError(t, setErr)
	require.NoError(t, removeErr)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	require.Len(t, rec.asked, 2)
	assert.Equal(t, "/v1/credentials/claude%20code%2Fx", rec.asked[0].path)
	assert.Equal(t, "/v1/credentials/claude%20code%2Fx", rec.asked[1].path)
}
