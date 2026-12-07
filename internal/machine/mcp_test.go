package machine_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
	"github.com/hubloo/remember/internal/machine"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// bound is how long a test waits for a command to end: far beyond what a busy machine takes.
const bound = time.Minute

// written is when the records of the tests were written.
var written = time.Date(2026, 11, 30, 9, 41, 0, 0, time.Local)

// syncBuffer is a buffer a command writes while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// startMCP runs `remember mcp` as an agent does, and connects the agent to it over its standard
// input and output. Closing the agent at the end of the test ends the command, which must succeed.
func startMCP(t *testing.T) (*sdk.ClientSession, *syncBuffer) {
	t.Helper()
	agentIn, commandOut := io.Pipe()
	commandIn, agentOut := io.Pipe()
	errOut := &syncBuffer{}
	done := make(chan error, 1)
	root := cli.Program{Name: "remember", Commands: machine.Commands(machine.Deps{Agents: []agent.New{claudecode.New}})}.Command()
	root.SetArgs([]string{"mcp"})
	root.SetIn(commandIn)
	root.SetOut(commandOut)
	root.SetErr(errOut)
	go func() {
		err := root.ExecuteContext(context.WithoutCancel(t.Context()))
		_ = commandOut.Close()
		done <- err
	}()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "agent", Version: "v1"}, nil).
		Connect(t.Context(), &sdk.IOTransport{Reader: agentIn, Writer: agentOut}, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = session.Close()
		select {
		case err := <-done:
			require.NoError(t, err, "the end of the session is the end of the command")
		case <-time.After(bound):
			t.Fatal("the command did not end with the session")
		}
	})
	return session, errOut
}

// search calls the tool search as the agent would, and returns the text it answered and whether it
// is an error.
func search(t *testing.T, session *sdk.ClientSession, query string) (string, bool) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "search", Arguments: map[string]any{"query": query}})
	require.NoError(t, err, "a tool answers, even when it refuses")
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*sdk.TextContent)
	require.True(t, ok, "a text")
	return content.Text, result.IsError
}

// searching answers a search in golang with one fact, and keeps what it was asked.
func searching(asked *rememberv1.SearchRequest) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readMessage(r, asked); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		writeMessage(w, r, http.StatusOK, &rememberv1.SearchResponse{Results: []*rememberv1.SearchResult{{
			Id: 1204, Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_PROJECT,
			Project:   &rememberv1.ProjectRef{Key: golang.Key, Organization: golang.Organization, Name: golang.Name},
			CreatedAt: timestamppb.New(written), Line: "The tests of the runtime run with -short on a laptop",
		}}})
	}
}

func TestMCPServesTheToolsInTheProjectOfTheWorkingFolder(t *testing.T) {
	home := homes(t)
	inProject(t)
	asked := &rememberv1.SearchRequest{}
	serveSocket(t, home, api{"POST /v1/search": searching(asked)})
	session, errOut := startMCP(t)

	text, isError := search(t, session, "runtime tests")

	assert.False(t, isError, text)
	assert.Equal(t, "#1204 (fact · go · 2026-11-30) The tests of the runtime run with -short on a laptop", text)
	assert.Equal(t, "runtime tests", asked.GetQuery())
	assert.Equal(t, golang.Key, asked.GetProject().GetKey(), "the project of the working folder")
	assert.Empty(t, errOut.String())
	assert.FileExists(t, home.HooksLog())
}

func TestMCPLogsWhatFailsToTheLogOfTheHooks(t *testing.T) {
	home := homes(t)
	inProject(t)
	session, _ := startMCP(t)

	text, isError := search(t, session, "runtime tests")

	assert.True(t, isError)
	assert.Equal(t, "the memory server is unreachable; nothing was read", text)
	log := readLog(t, home.HooksLog())
	assert.Contains(t, log, `"command":"mcp"`)
	assert.Contains(t, log, "the memory server is unreachable")
	assert.NotContains(t, log, "runtime tests", "what a session holds is never logged")
	info, err := os.Stat(home.HooksLog())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

// readLog reads the log at path, empty when there is none yet.
func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	require.NoError(t, err)
	return string(data)
}

func TestMCPLogsToTheStandardErrorWhenItsLogCannotBeOpened(t *testing.T) {
	home := homes(t)
	inProject(t)
	require.NoError(t, os.MkdirAll(home.HooksLog(), 0o700), "a folder where the log goes")
	session, errOut := startMCP(t)

	_, isError := search(t, session, "build cache")

	assert.True(t, isError)
	assert.Contains(t, errOut.String(), "the log of the hooks cannot be opened")
	assert.Contains(t, errOut.String(), "the memory server is unreachable")
}

func TestMCPServesASessionInNoProjectItCannotRead(t *testing.T) {
	home := homes(t)
	t.Setenv("HOME", "")
	t.Setenv("REMEMBER_LOG_LEVEL", "loud")
	asked := &rememberv1.SearchRequest{}
	serveSocket(t, home, api{"POST /v1/search": searching(asked)})
	session, _ := startMCP(t)

	text, isError := search(t, session, "runtime tests")

	assert.False(t, isError, text)
	assert.Nil(t, asked.GetProject(), "no project")
	log := readLog(t, home.HooksLog())
	assert.Contains(t, log, "the session works in no project")
	assert.Contains(t, log, "the log level is not one of debug, info, warn and error")
}

func TestMCPFailsWhenThePairingCannotBeRead(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	r := run(t, []string{"mcp"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "PAIRING_EXPOSED")
	assert.Contains(t, readLog(t, home.HooksLog()), "the memory cannot be reached")
}

func TestMCPLogsWhyAHomeWithoutAPairingWhoseSocketDoesNotFitReachesNoServer(t *testing.T) {
	home := longHomes(t)

	r := run(t, []string{"mcp"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
	log := readLog(t, home.HooksLog())
	assert.Contains(t, log, "the memory cannot be reached")
	assert.Contains(t, log, "INVALID_HOME")
}

// initialize is the first request an agent sends the MCP server of its session.
const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
	`"capabilities":{},"clientInfo":{"name":"agent","version":"1.0.0"}}}` + "\n"

func TestMCPServesNothingWhereRememberIsSwitchedOff(t *testing.T) {
	home := homes(t)
	t.Setenv("REMEMBER_INTERNAL", "1")

	r := runWith(t, strings.NewReader(initialize), []string{"mcp"})
	t.Setenv("REMEMBER_HOME", "relative")
	relative := runWith(t, strings.NewReader(initialize), []string{"mcp"})

	for _, r := range []result{r, relative} {
		assert.Equal(t, 0, r.code, r.errOut)
		assert.Empty(t, r.out, "no tool is served")
		assert.Empty(t, r.errOut)
	}
	assert.NoDirExists(t, home.Dir, "the home is never read, not even for its log")
}

func TestMCPNeedsAHome(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	r := run(t, []string{"mcp"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
}
