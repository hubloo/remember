package hook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/capture/patterns"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/hook"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// session is the id of the session of the tests, as Claude Code makes them.
const session = "5f0c2a1e-7b3d-4c8e-9a61-2d4f6b8e0c13"

// now is the clock of the tests.
var now = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// garden is the project of the folder of the tests.
var garden = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

// githubToken is a token of the format of GitHub, made up, built so that no scanner reads one here.
var githubToken = "ghp_" + strings.Repeat("a1B2c3D4e5", 4)[:36]

// ready is the recall of a turn, ready with one item.
var ready = &rememberv1.GetRecallResponse{
	State: rememberv1.RecallState_RECALL_STATE_READY,
	Items: []*rememberv1.RecallItem{{
		Id: 91002, Kind: rememberv1.Kind_KIND_JOURNAL_ENTRY, CreatedAt: timestamppb.New(time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)),
		FirstLine: "Commitlint scopes are discovered from the folders; a merge commit failed the check.",
		Takeaway:  "Use the existing commitlint config, do not hand-write scopes.",
	}},
}

const readyBlock = "Memory for this message:\n- #91002 (journal · 3 Dec) Commitlint scopes are discovered from the folders; " +
	"a merge commit failed the check. → Use the existing commitlint config, do not hand-write scopes."

// server is a server of the tests over the Unix socket of a home folder: it answers each route of
// the hooks as the test says, and keeps what it was asked.
type server struct {
	mu sync.Mutex
	// recap answers GetRecap; recall answers GetRecall for a turn, NOT_FOUND for one it has not.
	recap   *rememberv1.GetRecapResponse
	recalls map[uint32]*rememberv1.GetRecallResponse
	// turns answers SubmitTurns; nil accepts every turn.
	turns func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int)
	// hold, when set, keeps the answers of the routes it names until the request ends.
	hold map[string]bool
	// gates, when set, keep the answers of the routes they name until the test opens them.
	gates map[string]*gate
	// fail, when set, is the status of the error the routes it names answer.
	fail map[string]int
	// failures, when set, are the statuses of the errors the next questions of a recall answer, one
	// each.
	failures []int
	// delay is how long the server takes to answer each request, and handshake how much longer the
	// first of each connection, as a server far from the machine over TLS.
	delay, handshake time.Duration
	// older, when set, makes the server one older than the header of the versions of its API: its
	// answers name none, and a client reads its version for a call that failed.
	older bool

	versions     int
	recapAsked   []*rememberv1.GetRecapRequest
	started      []*rememberv1.StartRecallRequest
	recallsAsked []uint32
	submitted    []*rememberv1.SubmitTurnsRequest
	ended        []*rememberv1.EndSessionRequest
}

func newServer() *server {
	return &server{
		recap:   &rememberv1.GetRecapResponse{},
		recalls: map[uint32]*rememberv1.GetRecallResponse{},
		hold:    map[string]bool{},
		gates:   map[string]*gate{},
		fail:    map[string]int{},
	}
}

// gate keeps the answers of a route until the test opens it, and tells the test of the first
// requests it keeps.
type gate struct {
	arrived chan struct{}
	open    chan struct{}
}

// waitArrived waits for a request of the route of g.
func (g *gate) waitArrived(t testing.TB) {
	t.Helper()
	select {
	case <-g.arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("no request arrived")
	}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.versions++
		s.mu.Unlock()
		write(w, http.StatusOK, &rememberv1.GetVersionResponse{Version: "v0.0.0", ApiVersions: []string{"v1"}})
	})
	mux.HandleFunc("GET /v1/recap", func(w http.ResponseWriter, r *http.Request) {
		if s.held(r, "recap") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.recapAsked = append(s.recapAsked, &rememberv1.GetRecapRequest{Project: &rememberv1.ProjectRef{
			Key: r.URL.Query().Get("project.key"), Organization: r.URL.Query().Get("project.organization"), Name: r.URL.Query().Get("project.name"),
		}})
		if s.recap == nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL")
			return
		}
		write(w, http.StatusOK, s.recap)
	})
	mux.HandleFunc("POST /v1/recalls", func(w http.ResponseWriter, r *http.Request) {
		req := &rememberv1.StartRecallRequest{}
		if !read(w, r, req) || s.held(r, "start") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if status := s.fail["start"]; status != 0 {
			writeError(w, status, codes[status])
			return
		}
		s.started = append(s.started, req)
		write(w, http.StatusOK, &rememberv1.StartRecallResponse{})
	})
	mux.HandleFunc("GET /v1/recalls/{session}/{turn}", func(w http.ResponseWriter, r *http.Request) {
		if s.held(r, "recall") {
			return
		}
		turn, _ := strconv.ParseUint(r.PathValue("turn"), 10, 32)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.recallsAsked = append(s.recallsAsked, uint32(turn))
		if len(s.failures) > 0 {
			status := s.failures[0]
			s.failures = s.failures[1:]
			writeError(w, status, codes[status])
			return
		}
		answer, ok := s.recalls[uint32(turn)]
		if !ok {
			writeError(w, http.StatusNotFound, "NOT_FOUND")
			return
		}
		write(w, http.StatusOK, answer)
	})
	mux.HandleFunc("POST /v1/turns", func(w http.ResponseWriter, r *http.Request) {
		req := &rememberv1.SubmitTurnsRequest{}
		if !read(w, r, req) || s.held(r, "turns") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.submitted = append(s.submitted, req)
		if s.turns != nil {
			answer, status := s.turns(req)
			if status != http.StatusOK {
				writeError(w, status, codes[status])
				return
			}
			write(w, http.StatusOK, answer)
			return
		}
		write(w, http.StatusOK, acceptAll(req))
	})
	mux.HandleFunc("POST /v1/sessions/{session}/end", func(w http.ResponseWriter, r *http.Request) {
		req := &rememberv1.EndSessionRequest{}
		if !read(w, r, req) || s.held(r, "end") {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if status := s.fail["end"]; status != 0 {
			writeError(w, status, codes[status])
			return
		}
		s.ended = append(s.ended, req)
		write(w, http.StatusOK, &rememberv1.EndSessionResponse{})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		delay := s.delay
		if first, ok := r.Context().Value(connection{}).(*atomic.Bool); ok && !first.Swap(true) {
			delay += s.handshake
		}
		if !s.older {
			w.Header().Set("Remember-Api-Versions", "v1")
		}
		s.mu.Unlock()
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// connection is the key of the context of a connection to the server: whether it served a request.
type connection struct{}

// slow makes the server answer each request after delay, and the first of each connection after
// handshake more.
func (s *server) slow(delay, handshake time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay, s.handshake = delay, handshake
}

// versionsAsked returns how many times the server was asked its version.
func (s *server) versionsAsked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versions
}

// codes are the codes of the errors of the server by their status.
var codes = map[int]string{
	http.StatusBadRequest:            "INVALID_ARGUMENT",
	http.StatusRequestEntityTooLarge: "PAYLOAD_TOO_LARGE",
	http.StatusInternalServerError:   "INTERNAL",
	http.StatusServiceUnavailable:    "UNAVAILABLE",
}

// failRoute answers route with an error of status, or as it should for 0.
func (s *server) failRoute(route string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[route] = status
}

// failRecalls answers the next questions of a recall with an error of each status, one each.
func (s *server) failRecalls(statuses ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, statuses...)
}

// holdRoute keeps the answers of route until their requests end, or answers them again.
func (s *server) holdRoute(route string, hold bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold[route] = hold
}

// answerRecall answers the recall of turn with answer.
func (s *server) answerRecall(turn uint32, answer *rememberv1.GetRecallResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recalls[turn] = answer
}

// answerRecap answers the recap with answer.
func (s *server) answerRecap(answer *rememberv1.GetRecapResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recap = answer
}

// answerTurns answers the requests of turns with answer.
func (s *server) answerTurns(answer func(req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turns = answer
}

// asked returns the turns whose recall the server was asked for.
func (s *server) asked() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint32{}, s.recallsAsked...)
}

// gateRoute keeps the answers of route until the test opens the gate it returns.
func (s *server) gateRoute(route string) *gate {
	g := &gate{arrived: make(chan struct{}, 16), open: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gates[route] = g
	return g
}

// held keeps the answer of route until its gate opens, and until the request ends when the test
// holds it.
func (s *server) held(r *http.Request, route string) bool {
	s.mu.Lock()
	hold, g := s.hold[route], s.gates[route]
	s.mu.Unlock()
	if g != nil {
		select {
		case g.arrived <- struct{}{}:
		default:
		}
		select {
		case <-g.open:
		case <-r.Context().Done():
			return true
		}
	}
	if hold {
		<-r.Context().Done()
	}
	return hold
}

// acceptAll accepts every turn of req.
func acceptAll(req *rememberv1.SubmitTurnsRequest) *rememberv1.SubmitTurnsResponse {
	answer := &rememberv1.SubmitTurnsResponse{}
	for _, t := range req.GetTurns() {
		answer.Accepted = append(answer.Accepted, &rememberv1.TurnKey{SessionId: t.GetSessionId(), TurnIndex: t.GetTurnIndex()})
	}
	return answer
}

// sent returns the turns the server was sent, in order, as session/index.
func (s *server) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for _, req := range s.submitted {
		for _, t := range req.GetTurns() {
			keys = append(keys, fmt.Sprintf("%s/%d", t.GetSessionId(), t.GetTurnIndex()))
		}
	}
	return keys
}

func read(w http.ResponseWriter, r *http.Request, m proto.Message) bool {
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = protojson.Unmarshal(data, m)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT")
		return false
	}
	return true
}

func write(w http.ResponseWriter, status int, m proto.Message) {
	data, err := protojson.Marshal(m)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, status int, code string) {
	write(w, status, &rememberv1.Error{Code: code, Message: "refused by the test"})
}

// newHome returns a home folder short enough for its socket, removed when the test ends.
func newHome(t testing.TB) config.Home {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rh-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return config.Home{Dir: dir}
}

// serve serves s on the Unix socket of home until the test ends.
func (s *server) serve(t testing.TB, home config.Home) {
	t.Helper()
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", home.Socket())
	require.NoError(t, err)
	srv := &http.Server{
		Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return context.WithValue(ctx, connection{}, new(atomic.Bool))
		},
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// identifier tells the project of every folder, and counts how many times it was asked.
type identifier struct {
	mu    sync.Mutex
	asked int
	p     project.Project
	err   error
}

func (i *identifier) Identify(context.Context, string) (project.Project, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.asked++
	return i.p, i.err
}

// logBuffer is the log of the hooks of a machine, which hooks that run at once write together.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// machine is a machine of the tests: its home folder, a server over its socket, the folder of the
// session in a checkout, and the transcript of the session.
type machine struct {
	t        testing.TB
	home     config.Home
	userHome string
	folder   string
	server   *server
	projects *identifier
	queue    capture.Queue
	parts    hook.Parts
	logs     *logBuffer
	// transcript is the file of the transcript of the session, which turn writes.
	transcript string
	turns      int
	calls      int
	// session is the id of the session the hooks run for.
	session string
	// lines are the lines of the transcript not written yet, which the next hook finds written.
	lines *bytes.Buffer
}

// newMachine returns a machine whose server answers, in a checkout of garden.
func newMachine(t testing.TB) *machine {
	t.Helper()
	m := &machine{t: t, home: newHome(t), server: newServer(), projects: &identifier{p: garden}, logs: &logBuffer{}, session: session, lines: &bytes.Buffer{}}
	m.userHome = filepath.Join(m.home.Dir, "user")
	m.folder = filepath.Join(m.userHome, "code", "go")
	require.NoError(t, os.MkdirAll(filepath.Join(m.folder, ".git"), 0o700))
	m.transcript = filepath.Join(m.home.Dir, "transcript.jsonl")
	m.server.serve(t, m.home)
	m.queue = files.New(m.home.Queue(), 0, zerolog.Nop())
	m.parts = hook.Parts{
		Agent:    claudecode.New(agent.Folders{Home: m.userHome}),
		Queue:    m.queue,
		Filter:   patterns.New(),
		Projects: m.projects,
		Home:     m.home,
		UserHome: m.userHome,
		// Budgets far above what the tests take, side by side on a busy runner: a test that holds a
		// route sets the budget it waits for.
		Budgets: hook.Budgets{Hook: time.Minute, Recap: time.Minute, Recall: time.Minute, Send: time.Minute, End: time.Minute, Watch: time.Minute, Poll: 5 * time.Millisecond},
		Now:     func() time.Time { return now },
		Log:     zerolog.New(m.logs),
	}
	return m
}

// run runs the hook of moment with the event of Claude Code input, and returns what it wrote. Each
// hook has a client of its own, as each runs in a process of its own, unless the parts name one.
func (m *machine) run(moment agent.Moment, input map[string]any) string {
	m.t.Helper()
	return <-m.aside(m.parts, moment, input)
}

// recall runs the hook of a message the agent does not wait for, as setup installs it, which
// starts the recall and watches it, with the event input; and returns what it writes once it ends.
func (m *machine) recall(input map[string]any) <-chan string {
	m.t.Helper()
	parts := m.parts
	parts.Async, parts.Watch = true, true
	return m.aside(parts, agent.MomentUserMessage, input)
}

// aside runs the hook of moment with parts, and returns what it writes once it ends.
func (m *machine) aside(parts hook.Parts, moment agent.Moment, input map[string]any) <-chan string {
	m.t.Helper()
	data, err := json.Marshal(input)
	require.NoError(m.t, err)
	m.flush()
	if parts.Server == nil {
		parts.Server, err = client.New(m.home, file.New(m.home.ClientDir()))
		require.NoError(m.t, err)
	}
	written := make(chan string, 1)
	go func() {
		var out bytes.Buffer
		hook.New(parts).Run(context.Background(), moment, bytes.NewReader(data), &out)
		written <- out.String()
	}()
	return written
}

// event returns the input Claude Code gives the hook of event, with more.
func (m *machine) event(event string, more map[string]any) map[string]any {
	input := map[string]any{
		"hook_event_name": event,
		"session_id":      m.session,
		"cwd":             m.folder,
		"transcript_path": m.transcript,
	}
	for k, v := range more {
		input[k] = v
	}
	return input
}

// start runs the hook of the start of the session, and returns the context it adds.
func (m *machine) start() string {
	m.t.Helper()
	return addedContext(m.t, m.run(agent.MomentSessionStart, m.event("SessionStart", map[string]any{"source": "startup"})))
}

// message runs the hook of a message of the user, which the transcript then holds.
func (m *machine) message(text string) {
	m.t.Helper()
	out := m.run(agent.MomentUserMessage, m.event("UserPromptSubmit", map[string]any{"prompt": text}))
	require.Empty(m.t, out, "a message of the user is answered nothing")
	m.appendLine(map[string]any{"type": "user", "uuid": fmt.Sprintf("u-%d", m.turns+1), "timestamp": now.Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": text}})
}

// action runs the hook of an action, and returns the context it adds.
func (m *machine) action() string {
	m.t.Helper()
	return addedContext(m.t, m.run(agent.MomentAction, m.event("PostToolBatch", map[string]any{"tool_calls": []any{map[string]any{"tool_name": "Bash"}}})))
}

// tool writes in the transcript a call of tool with input, and its output.
func (m *machine) tool(tool string, input map[string]any, output string) {
	m.t.Helper()
	m.calls++
	id := fmt.Sprintf("toolu_%d", m.calls)
	m.appendLine(map[string]any{"type": "assistant", "uuid": id + "-a", "timestamp": now.Add(time.Second).Format(time.RFC3339Nano), "message": map[string]any{
		"model": "claude-opus-5", "id": "msg_" + id, "role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}},
	}})
	m.appendLine(map[string]any{"type": "user", "uuid": id + "-r", "timestamp": now.Add(2 * time.Second).Format(time.RFC3339Nano), "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": output}},
	}})
}

// answer writes the answer of the agent in the transcript, then runs the hook of the end of the
// turn.
func (m *machine) answer(text string) {
	m.t.Helper()
	require.Empty(m.t, <-m.answering(text), "the end of a turn is answered nothing")
}

// answering writes the answer of the agent in the transcript, then starts the hook of the end of
// the turn, and returns what it writes once it ends.
func (m *machine) answering(text string) <-chan string {
	m.t.Helper()
	m.turns++
	m.appendLine(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("a-%d", m.turns), "timestamp": now.Add(3 * time.Second).Format(time.RFC3339Nano), "message": map[string]any{
		"model": "claude-opus-5", "id": fmt.Sprintf("msg_a%d", m.turns), "role": "assistant",
		"content": []any{map[string]any{"type": "text", "text": text}},
	}})
	return m.aside(m.parts, agent.MomentTurnEnd, m.event("Stop", map[string]any{"last_assistant_message": text}))
}

// end runs the hook of the end of the session.
func (m *machine) end(reason string) {
	m.t.Helper()
	out := m.run(agent.MomentSessionEnd, m.event("SessionEnd", map[string]any{"reason": reason}))
	require.Empty(m.t, out, "the end of a session is answered nothing")
}

func (m *machine) appendLine(line map[string]any) {
	m.t.Helper()
	data, err := json.Marshal(line)
	require.NoError(m.t, err)
	m.lines.Write(append(data, '\n'))
}

// flush writes the lines of the transcript not written yet.
func (m *machine) flush() {
	m.t.Helper()
	if m.lines.Len() == 0 {
		return
	}
	f, err := os.OpenFile(m.transcript, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	require.NoError(m.t, err)
	_, err = m.lines.WriteTo(f)
	require.NoError(m.t, err)
	require.NoError(m.t, f.Close())
}

// pending returns how many records the queue of session holds.
func (m *machine) pending(session string) int {
	m.t.Helper()
	batch, err := m.queue.Pending(context.Background(), session)
	require.NoError(m.t, err)
	return len(batch.Records)
}

// otherSession is the id of another session of the machine.
const otherSession = "8a1d3f2e-0c4b-4e7a-b5d6-1f2e3d4c5b6a"

// other returns a machine of the same home folder, for another session working in the same
// checkout with a transcript of its own.
func (m *machine) other() *machine {
	o := *m
	o.session, o.turns, o.calls, o.lines = otherSession, 0, 0, &bytes.Buffer{}
	o.transcript = filepath.Join(m.home.Dir, otherSession+".jsonl")
	return &o
}

// down stops the server from answering until up.
func (m *machine) down() {
	m.t.Helper()
	require.NoError(m.t, os.Remove(m.home.Socket()))
}

// up serves the server again.
func (m *machine) up() {
	m.t.Helper()
	m.server.serve(m.t, m.home)
}

// addedContext returns the added context of the answer of a hook of Claude Code; empty for no
// answer.
func addedContext(t testing.TB, out string) string {
	t.Helper()
	if out == "" {
		return ""
	}
	var answer struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &answer), out)
	return answer.HookSpecificOutput.AdditionalContext
}

// logLines returns the lines the hooks of m logged.
func (m *machine) logLines() []map[string]any {
	m.t.Helper()
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(m.logs.String()), "\n") {
		if l == "" {
			continue
		}
		var line map[string]any
		require.NoError(m.t, json.Unmarshal([]byte(l), &line), l)
		lines = append(lines, line)
	}
	return lines
}
