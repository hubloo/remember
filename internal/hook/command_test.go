package hook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// command runs `remember hook` with args and the event input in the environment of m, and returns
// what it wrote and the error it ended with.
func (m *machine) command(input map[string]any, args ...string) (string, error) {
	m.t.Helper()
	m.flush()
	data, err := json.Marshal(input)
	require.NoError(m.t, err)
	cmd := hook.Command()
	cmd.SetArgs(args)
	cmd.SetIn(bytes.NewReader(data))
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = cmd.ExecuteContext(context.Background())
	assert.Empty(m.t, errOut.String(), "a hook writes nothing on its error output")
	return out.String(), err
}

// newCommandMachine returns a machine whose environment the command reads.
func newCommandMachine(t *testing.T) *machine {
	t.Helper()
	m := newMachine(t)
	t.Setenv("REMEMBER_HOME", m.home.Dir)
	t.Setenv("HOME", m.userHome)
	t.Setenv("REMEMBER_INTERNAL", "")
	t.Setenv("REMEMBER_LOG_LEVEL", "")
	return m
}

func TestTheCommandRunsTheHookOfItsMoment(t *testing.T) {
	m := newCommandMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})

	out, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	assert.Equal(t, recapText, addedContext(t, out))
	require.Len(t, m.server.recapAsked, 1)
	assert.Equal(t, "folder:go", m.server.recapAsked[0].GetProject().GetKey(), "the project of the folder, a checkout without a remote")
}

func TestTheCommandLogsToTheLogOfTheHooks(t *testing.T) {
	m := newCommandMachine(t)

	_, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	info, err := os.Stat(m.home.HooksLog())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	data, err := os.ReadFile(m.home.HooksLog())
	require.NoError(t, err)
	assert.Contains(t, string(data), `"moment":"session-start"`)
}

func TestTheCommandStartsTheLogOfTheHooksAgainPastItsSize(t *testing.T) {
	m := newCommandMachine(t)
	require.NoError(t, os.MkdirAll(m.home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(m.home.HooksLog(), bytes.Repeat([]byte("x"), 8<<20+1), 0o600))

	_, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	info, err := os.Stat(m.home.HooksLog())
	require.NoError(t, err)
	assert.Less(t, info.Size(), int64(4<<10))
	_, err = os.Stat(m.home.HooksLog() + ".1")
	assert.NoError(t, err, "the log before is kept beside it")
}

func TestTheCommandDoesNothingInTheClaudeCodeOfTheServer(t *testing.T) {
	m := newCommandMachine(t)
	t.Setenv("REMEMBER_INTERNAL", "1")
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})

	out, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Empty(t, m.server.recapAsked)
	_, err = os.Stat(m.home.ClientDir())
	assert.True(t, os.IsNotExist(err), "nothing is written, not even a log")
}

func TestTheCommandNeverFails(t *testing.T) {
	m := newCommandMachine(t)
	for name, args := range map[string][]string{
		"no moment":      {},
		"unknown moment": {"lunch"},
		"unknown agent":  {"session-start", "--agent", "another"},
		"unknown flag":   {"session-start", "--from-a-newer-remember"},
		"wrong value":    {"session-start", "--async=maybe"},
		"missing value":  {"session-start", "--agent"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := m.command(m.event("SessionStart", nil), args...)

			require.NoError(t, err)
			assert.Empty(t, out)
		})
	}
}

func TestTheCommandDoesNotFailTheAgentWhenItPanics(t *testing.T) {
	m := newCommandMachine(t)
	hook.PanicWiring(t)

	out, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	assert.Empty(t, out)
	data, err := os.ReadFile(m.home.HooksLog())
	require.NoError(t, err)
	assert.Contains(t, string(data), "hook failed")
}

func TestEachHookChecksTheVersionOfTheServerOnTheAnswerOfItsCall(t *testing.T) {
	m := newCommandMachine(t)
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})

	for range 3 {
		_, err := m.command(m.event("PostToolBatch", nil), "action")
		require.NoError(t, err)
	}

	assert.Len(t, m.server.asked(), 3)
	assert.Zero(t, m.server.versionsAsked(), "the answers name the versions of the API")
}

func TestAHookAnsweredByAnOlderServerReadsNoVersion(t *testing.T) {
	m := newCommandMachine(t)
	m.server.older = true
	m.message("Why does the planner skip the beds?")
	m.server.answerRecall(1, &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_PENDING})

	for range 3 {
		_, err := m.command(m.event("PostToolBatch", nil), "action")
		require.NoError(t, err)
	}

	assert.Len(t, m.server.asked(), 3)
	assert.Zero(t, m.server.versionsAsked(), "the version could change nothing of a success")
}

func TestTheCommandDoesNothingWithAHomeItRefuses(t *testing.T) {
	m := newCommandMachine(t)
	t.Setenv("REMEMBER_HOME", "relative/home")

	out, err := m.command(m.event("SessionStart", nil), "session-start")

	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Empty(t, m.server.recapAsked)
}

func TestTheCommandQueuesTheTurnsOfAMachineWhosePairingDoesNotRead(t *testing.T) {
	m := newCommandMachine(t)
	m.message("Why does the planner skip the beds?")
	require.NoError(t, os.WriteFile(filepath.Join(m.home.ClientDir(), client.PairingFile), []byte("{not json"), 0o600))
	m.lines.WriteString(`{"type":"assistant","uuid":"a-1","message":{"model":"claude-opus-5","role":"assistant","content":[{"type":"text","text":"Because."}]}}` + "\n")

	_, err := m.command(m.event("Stop", map[string]any{"last_assistant_message": "Because."}), "turn-end")

	require.NoError(t, err)
	assert.Equal(t, 1, m.pending(session))
	assert.Empty(t, m.server.sent())
	data, err := os.ReadFile(m.home.HooksLog())
	require.NoError(t, err)
	assert.Contains(t, string(data), "INVALID_PAIRING", "the log says why")
}

func TestTheCommandGoesOnAtEveryMomentWithoutAClient(t *testing.T) {
	m := newCommandMachine(t)
	// The command reads the clock of the machine: the recap is kept on it too.
	m.parts.Now = time.Now
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.Now()})
	m.start()
	m.message("Why does the planner skip the beds?")
	require.NoError(t, os.WriteFile(filepath.Join(m.home.ClientDir(), client.PairingFile), []byte("{not json"), 0o600))
	m.server.answerRecall(1, ready)

	out, err := m.command(m.event("SessionStart", nil), "session-start")
	require.NoError(t, err)
	assert.Contains(t, addedContext(t, out), "_Cached less than a minute ago")
	out, err = m.command(m.event("PostToolBatch", nil), "action")
	require.NoError(t, err)
	assert.Empty(t, out)
	out, err = m.command(m.event("UserPromptSubmit", map[string]any{"prompt": "fix it"}), "user-message")
	require.NoError(t, err)
	assert.Empty(t, out)
	out, err = m.command(m.event("SessionEnd", nil), "session-end")
	require.NoError(t, err)
	assert.Empty(t, out)

	assert.Equal(t, 1, m.pending(session), "the end waits in the queue")
	assert.Len(t, m.server.started, 1)
	assert.Empty(t, m.server.asked())
}

func TestTheCommandGivesAHookTheAgentDoesNotWaitForTheSecondsOfAFarServer(t *testing.T) {
	m := newCommandMachine(t)
	m.server.slow(400*time.Millisecond, 0)
	message := m.event("UserPromptSubmit", map[string]any{"prompt": "Why does the planner skip the beds?"})

	_, err := m.command(message, "user-message")
	require.NoError(t, err)
	_, err = m.command(message, "user-message", "--async")
	require.NoError(t, err)

	data, err := os.ReadFile(m.home.HooksLog())
	require.NoError(t, err)
	var started []bool
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var fields map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &fields))
		if fields["message"] == "hook" {
			started = append(started, fields["recall"] == true)
		}
	}
	assert.Equal(t, []bool{false, true}, started, "the hook the agent waits for gives up within the budget of a recall")
}

func TestTheHookOfAMessageOfAnOlderSetupLeavesItsRecallToTheActions(t *testing.T) {
	m := newCommandMachine(t)
	m.server.answerRecall(1, pending)
	input := m.local("Why does the planner skip the beds?", "p-1")

	_, err := m.command(input, "user-message", "--async")
	require.NoError(t, err)

	data, err := os.ReadFile(m.home.HooksLog())
	require.NoError(t, err)
	var line map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(string(data))), &line))
	assert.Equal(t, true, line["recall"])
	assert.NotContains(t, line, "polled", "the hook does not watch, which the handler of an older setup would kill it for")
	m.server.answerRecall(1, ready)
	assert.Equal(t, readyBlock, m.action())
}

func TestTheCommandGivesTheHookOfAMessageTheAgentWaitsForItsTurnAlone(t *testing.T) {
	m := newCommandMachine(t)

	_, err := m.command(m.event("UserPromptSubmit", map[string]any{"prompt": "Why does the planner skip the beds?"}), "user-message", "--local")

	require.NoError(t, err)
	assert.Empty(t, m.server.started, "the recall is left to the hook the agent does not wait for")
	states, err := filepath.Glob(filepath.Join(m.home.ClientDir(), "sessions", "*.json"))
	require.NoError(t, err)
	assert.Len(t, states, 1, "the turn is kept")
}
