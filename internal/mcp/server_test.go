package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mocks"
	"github.com/hubloo/remember/internal/project"
)

// bound is how long a test waits for the server to end: far beyond what a busy machine takes.
const bound = time.Minute

// here is the project of the sessions of the tests.
var here = project.Project{Key: "github.com/hubloo/remember", Organization: "github.com/hubloo", Name: "remember"}

// connect starts the server of a session in the project here and connects an agent to it.
func connect(t *testing.T, memory mcp.Memory, log zerolog.Logger) *sdk.ClientSession {
	t.Helper()
	return serve(t, mcp.NewServer(memory, here, log))
}

// serve connects an agent to server through the in-memory transport of the SDK. Closing the agent
// at the end of the test ends the server.
func serve(t *testing.T, server *mcp.Server) *sdk.ClientSession {
	t.Helper()
	serverEnd, agentEnd := sdk.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(context.WithoutCancel(t.Context()), serverEnd)
	}()
	agent := sdk.NewClient(&sdk.Implementation{Name: "agent", Version: "v1"}, nil)
	session, err := agent.Connect(t.Context(), agentEnd, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, session.Close())
		require.NoError(t, wait(t, done), "the end of the session is the end of the server")
	})
	return session
}

// call calls a tool as the agent would, and returns the text it answered and whether it is an error.
func call(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
	require.NoError(t, err, "a tool answers, even when it refuses")
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*sdk.TextContent)
	require.True(t, ok, "a text")
	return content.Text, result.IsError
}

// listed returns the tool named name as the agent lists it, and its input schema as JSON.
func listed(t *testing.T, session *sdk.ClientSession, name string) (*sdk.Tool, string) {
	t.Helper()
	tools, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		if tool.Name == name {
			schema, err := json.Marshal(tool.InputSchema)
			require.NoError(t, err)
			return tool, string(schema)
		}
	}
	require.Failf(t, "not listed", "no tool %s", name)
	return nil, ""
}

// lines is a writer of the logger that hands each line to the test, which waits for the one it
// expects rather than for the server to be done.
type lines chan string

func (l lines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

func receive(t *testing.T, l lines) string {
	t.Helper()
	select {
	case line := <-l:
		return line
	case <-time.After(bound):
		t.Fatal("nothing logged")
		return ""
	}
}

func TestEveryToolRefusesAnArgumentItDoesNotTake(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	for _, tool := range []string{"search", "get", "remember"} {
		answer, isError := call(t, session, tool, map[string]any{"level": "user"})

		assert.True(t, isError, tool)
		assert.Contains(t, answer, `unexpected additional properties ["level"]`, tool)
	}
}

func wait(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(bound):
		t.Fatal("the server did not end")
		return nil
	}
}

// pipes are the standard input and output of a server and the ends an agent holds.
type pipes struct {
	serverIn  *io.PipeReader
	serverOut *io.PipeWriter
	agent     *sdk.IOTransport
}

func newPipes() pipes {
	agentIn, serverOut := io.Pipe()
	serverIn, agentOut := io.Pipe()
	return pipes{serverIn: serverIn, serverOut: serverOut, agent: &sdk.IOTransport{Reader: agentIn, Writer: agentOut}}
}

func TestTheServerIntroducesItself(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	result := session.InitializeResult()

	assert.Equal(t, "remember", result.ServerInfo.Name)
	assert.NotEmpty(t, result.ServerInfo.Version)
	assert.Contains(t, result.Instructions, "Search it before you guess")
	capabilities, err := json.Marshal(result.Capabilities)
	require.NoError(t, err)
	assert.NotContains(t, string(capabilities), "logging", "the agent gets no log of the server")
}

func TestRunServesTheAgentUntilItClosesTheInput(t *testing.T) {
	p := newPipes()
	done := make(chan error, 1)
	go func() {
		done <- mcp.NewServer(mocks.NewMemory(t), here, zerolog.Nop()).Run(t.Context(), p.serverIn, p.serverOut)
	}()

	agent := sdk.NewClient(&sdk.Implementation{Name: "agent", Version: "v1"}, nil)
	session, err := agent.Connect(t.Context(), p.agent, nil)
	require.NoError(t, err)
	assert.Equal(t, "remember", session.InitializeResult().ServerInfo.Name)
	require.NoError(t, session.Close())

	require.NoError(t, wait(t, done))
}

func TestRunEndsWithItsContext(t *testing.T) {
	p := newPipes()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- mcp.NewServer(mocks.NewMemory(t), here, zerolog.Nop()).Run(ctx, p.serverIn, p.serverOut)
	}()
	agent := sdk.NewClient(&sdk.Implementation{Name: "agent", Version: "v1"}, nil)
	session, err := agent.Connect(t.Context(), p.agent, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	cancel()

	require.NoError(t, wait(t, done), "a server stopped is a server done")
}

// brokenWriter fails every write, as an output the agent no longer reads.
type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestRunFailsWhenItCannotAnswer(t *testing.T) {
	serverIn, agentOut := io.Pipe()
	t.Cleanup(func() { _ = agentOut.Close() })
	done := make(chan error, 1)
	go func() {
		done <- mcp.NewServer(mocks.NewMemory(t), here, zerolog.Nop()).Run(t.Context(), serverIn, brokenWriter{})
	}()

	_, err := io.WriteString(agentOut, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	require.NoError(t, err)

	require.ErrorContains(t, wait(t, done), "broken pipe")
}
