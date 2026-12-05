package hook_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/mocks"
	"github.com/hubloo/remember/internal/hook"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// lastLine returns the line a hook logs as it ends.
func (m *machine) lastLine() map[string]any {
	m.t.Helper()
	lines := m.logLines()
	require.NotEmpty(m.t, lines)
	return lines[len(lines)-1]
}

func TestAHookOfAnUnknownMomentDoesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	out := m.run("lunch", m.event("SessionStart", nil))

	assert.Empty(t, out)
	assert.Equal(t, "warn", m.lastLine()["level"])
	assert.Contains(t, m.lastLine()["error"], "UNKNOWN_MOMENT")
}

func TestAHookWhoseInputDoesNotReadDoesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	var out bytes.Buffer

	hook.New(m.parts).Run(context.Background(), agent.MomentSessionStart, strings.NewReader("not json"), &out)

	assert.Empty(t, out.String())
	assert.Contains(t, m.lastLine()["error"], "read the event")
	assert.Empty(t, m.server.recapAsked)
}

func TestAHookOfAnotherEventIsSkipped(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	out := m.run(agent.MomentSessionStart, m.event("Stop", nil))

	assert.Empty(t, out)
	assert.Equal(t, true, m.lastLine()["skipped"])
	assert.Empty(t, m.server.recapAsked)
}

func TestAHookOfASessionWithoutAValidIDDoesNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.session = "../../escape"

	assert.Empty(t, m.start())
	assert.Contains(t, m.lastLine()["error"], "INVALID_SESSION")
	assert.Empty(t, m.server.recapAsked)
}

func TestAHookThatPanicsDoesNotFailTheAgent(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	a := mocks.NewAgent(t)
	a.EXPECT().Parse(mock.Anything, agent.MomentSessionStart, mock.Anything).Panic("a bug")
	m.parts.Agent = a

	assert.NotPanics(t, func() { m.run(agent.MomentSessionStart, m.event("SessionStart", nil)) })
	assert.Equal(t, "error", m.lastLine()["level"])
}

func TestAHookLogsNothingTheSessionHolds(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: "# Memory\n- The beds rotate yearly.  #12\n", BuiltAt: timestamppb.New(now)})
	m.server.answerRecall(1, ready)
	m.start()
	m.message("Why does the planner skip the beds? " + githubToken)
	m.action()
	m.tool("Bash", map[string]any{"command": "grep -rn crop planner/"}, "planner/beds.go:12: if bed.Crop == nil")
	m.answer("Because they have no crop.")
	m.end("prompt_input_exit")

	logs := m.logs.String()
	require.NotEmpty(t, logs)
	for _, held := range []string{"planner", "beds", "crop", "Commitlint", githubToken, "rotate"} {
		assert.NotContains(t, logs, held)
	}
	for _, line := range m.logLines() {
		if line["message"] == "hook" {
			assert.Equal(t, session, line["session"])
			assert.Contains(t, line, "took")
		}
	}
}

func TestTheProjectOfASessionIsToldOncePerFolder(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.start()
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	assert.Equal(t, 1, m.projects.asked)

	m.folder = filepath.Join(m.userHome, "notes")
	m.message("and the notes?")

	assert.Equal(t, 2, m.projects.asked)
}

func TestASessionWhoseProjectCannotBeToldIsInNone(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.projects.err = errors.New("git failed")
	m.projects.p = project.Project{}

	m.start()

	require.Len(t, m.server.recapAsked, 1)
	assert.Empty(t, m.server.recapAsked[0].GetProject().GetKey())
}

func TestAProjectNamedInBytesThatAreNotUTF8IsAskedForValid(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.projects.p = project.Project{Key: "folder:go\xff", Name: "go\xff"}

	m.start()

	require.Len(t, m.server.recapAsked, 1)
	assert.Equal(t, "folder:go\uFFFD", m.server.recapAsked[0].GetProject().GetKey())
}

func TestAHookGoesOnWithoutTheStateOfItsSession(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	require.NoError(t, os.MkdirAll(m.home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(m.home.ClientDir(), "sessions"), []byte("a file"), 0o600))
	m.server.answerRecall(1, ready)

	m.message("Why does the planner skip the beds?")

	assert.Len(t, m.server.started, 1, "the recall starts all the same")
	assert.Empty(t, m.action(), "with nowhere to keep it, the recall is not asked for")
}
