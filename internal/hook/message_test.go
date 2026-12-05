package hook_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserMessageStartsTheRecallOfItsTurn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.message("fix it")
	m.answer("Fixed.")

	m.message("now the token " + githubToken + " leaks, why?")

	require.Len(t, m.server.started, 3)
	req := m.server.started[2]
	assert.Equal(t, "claude-code", req.GetAgent())
	assert.Equal(t, session, req.GetSessionId())
	assert.Equal(t, uint32(3), req.GetTurnIndex())
	assert.Equal(t, "github.com/golang/go", req.GetProject().GetKey())
	assert.Equal(t, "now the token [redacted github token] leaks, why?", req.GetMessage())
	assert.Equal(t, "Fixed.", req.GetPreviousMessage())
	assert.Equal(t, []string{"Why does the planner skip the beds?", "fix it"}, req.GetSessionSoFar())
}

func TestUserMessageForgetsARecallTheServerNeverGot(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	require.NoError(t, os.Remove(m.home.Socket()))
	m.message("Why does the planner skip the beds?")
	m.server.serve(t, m.home)
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
	assert.Empty(t, m.server.asked(), "nothing to ask for")
}

func TestUserMessageForgetsARecallTheServerRefused(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.failRoute("start", http.StatusBadRequest)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, ready)

	assert.Empty(t, m.action())
	assert.Empty(t, m.server.asked())
}

func TestUserMessageStartsNoRecallForAnEmptyMessage(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	m.message("  ")

	assert.Empty(t, m.server.started)
}

func TestUserMessageCutsAMessageTooLongForTheRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	m.message(strings.Repeat("\x01", 48<<10))

	require.Len(t, m.server.started, 1)
	data, err := json.Marshal(m.server.started[0].GetMessage())
	require.NoError(t, err)
	assert.Less(t, len(data), 256<<10, "the request fits its route, escapes included")
	assert.Contains(t, m.server.started[0].GetMessage(), "bytes cut")
}

func TestUserMessageGoesOnWithoutATranscriptThatReads(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	require.NoError(t, os.Mkdir(m.transcript, 0o700))

	out := m.run("user-message", m.event("UserPromptSubmit", map[string]any{"prompt": "Why?"}))

	assert.Empty(t, out)
	assert.Empty(t, m.server.started)
	assert.Contains(t, m.lastLine()["error"], "read the turn")
}

func TestTheStateOfASessionIsForItsOwnerAlone(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	m.message("Why does the planner skip the beds?")

	states, err := filepath.Glob(filepath.Join(m.home.ClientDir(), "sessions", "*.json"))
	require.NoError(t, err)
	require.Len(t, states, 1)
	info, err := os.Stat(states[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(states[0]))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
	data, err := os.ReadFile(states[0])
	require.NoError(t, err)
	assert.NotContains(t, string(data), "planner", "the state holds nothing of the session")
}
