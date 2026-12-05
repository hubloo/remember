package hook_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// plain is a secret filter that recognizes no secret, for the tests of the sizes, which the
// patterns would spend long on.
type plain struct{}

func (plain) Redact(text string) string { return text }

func (plain) NamesSecretFile(string) bool { return false }

var _ capture.SecretFilter = plain{}

// widest is a secret filter that keeps the length of the longest text it was given to redact.
type widest struct {
	capture.SecretFilter
	longest atomic.Int64
}

func (w *widest) Redact(text string) string {
	for n := int64(len(text)); ; {
		seen := w.longest.Load()
		if n <= seen || w.longest.CompareAndSwap(seen, n) {
			break
		}
	}
	return w.SecretFilter.Redact(text)
}

// lastTrace returns the last trace the server was sent.
func (m *machine) lastTrace() *rememberv1.TurnTrace {
	m.t.Helper()
	m.server.mu.Lock()
	defer m.server.mu.Unlock()
	require.NotEmpty(m.t, m.server.submitted)
	turns := m.server.submitted[len(m.server.submitted)-1].GetTurns()
	require.NotEmpty(m.t, turns)
	return turns[len(turns)-1]
}

func TestTurnEndSendsTheTraceOfTheTurn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "go test ./..."}, "ok  \tgarden/planner\t0.01s")
	m.tool("Edit", map[string]any{"file_path": filepath.Join(m.folder, "planner", "beds.go"), "old_string": "a", "new_string": "b"}, "done")

	m.answer("Because they have no crop.")

	trace := m.lastTrace()
	assert.Equal(t, "claude-code", trace.GetAgent())
	assert.Equal(t, session, trace.GetSessionId())
	assert.Equal(t, uint32(1), trace.GetTurnIndex())
	assert.Equal(t, "github.com/golang/go", trace.GetProject().GetKey())
	assert.Equal(t, "Why does the planner skip the beds?", trace.GetUserMessage())
	assert.Equal(t, "Because they have no crop.", trace.GetAnswer())
	assert.Equal(t, now, trace.GetStartedAt().AsTime())
	assert.Equal(t, now.Add(3*time.Second), trace.GetEndedAt().AsTime())
	require.Len(t, trace.GetActions(), 2)
	assert.True(t, proto.Equal(&rememberv1.Action{Tool: "Bash", Input: `{"command":"go test ./..."}`, Output: "ok  \tgarden/planner\t0.01s"}, trace.GetActions()[0]))
	assert.Equal(t, []string{"planner/beds.go"}, trace.GetFilesTouched())
	assert.Zero(t, m.pending(session), "the turn the server accepted leaves the queue")
}

func TestTurnEndRemovesTheSecretsOfEveryField(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("deploy with " + githubToken)
	m.tool("Bash", map[string]any{"command": "export TOKEN=" + githubToken}, "token: "+githubToken)
	m.tool("Read", map[string]any{"file_path": filepath.Join(m.folder, ".env")}, "API_KEY=anything")
	m.answer("Deployed with " + githubToken + ".")
	m.message("and now?")

	m.answer("Done.")

	for _, req := range m.server.submitted {
		data, err := proto.Marshal(req)
		require.NoError(t, err)
		assert.NotContains(t, string(data), githubToken)
		assert.NotContains(t, string(data), "API_KEY=anything")
	}
	trace := m.lastTrace()
	assert.Equal(t, "Deployed with [redacted github token].", trace.GetPreviousMessage())
	first := m.server.submitted[0].GetTurns()[0]
	assert.Equal(t, "deploy with [redacted github token]", first.GetUserMessage())
	assert.Equal(t, capture.DroppedOutput, first.GetActions()[1].GetOutput())
}

func TestTurnEndWritesTheFilesRelativeToTheCheckout(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.folder = filepath.Join(m.folder, "planner")
	require.NoError(t, os.MkdirAll(m.folder, 0o700))
	m.message("Rename the beds.")
	for _, f := range []string{
		filepath.Join(m.folder, "beds.go"),
		"crops.go",
		filepath.Join(m.userHome, "notes.md"),
		filepath.Join(filepath.Dir(m.folder), "README.md"),
	} {
		m.tool("Write", map[string]any{"file_path": f, "content": "x"}, "done")
	}

	m.answer("Renamed.")

	assert.Equal(t, []string{"planner/beds.go", "planner/crops.go", "README.md"}, m.lastTrace().GetFilesTouched())
}

func TestTurnEndWritesTheFilesOfAFolderWithoutGitRelativeToIt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.folder = filepath.Join(m.userHome, "notes")
	require.NoError(t, os.MkdirAll(m.folder, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(m.userHome, ".git"), 0o700))
	m.message("Write the plan.")
	m.tool("Write", map[string]any{"file_path": filepath.Join(m.folder, "plan.md"), "content": "x"}, "done")
	m.tool("Write", map[string]any{"file_path": filepath.Join(m.userHome, ".zshrc"), "content": "x"}, "done")

	m.answer("Written.")

	assert.Equal(t, []string{"plan.md"}, m.lastTrace().GetFilesTouched(), "the home folder is no checkout of the folders under it")
}

func TestTurnEndReadsTheFilesOfACheckoutReachedThroughALink(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	link := filepath.Join(m.home.Dir, "link")
	require.NoError(t, os.Symlink(m.folder, link))
	real, err := filepath.EvalSymlinks(m.folder)
	require.NoError(t, err)
	m.folder = link
	m.message("Rename the beds.")
	m.tool("Write", map[string]any{"file_path": filepath.Join(real, "beds.go"), "content": "x"}, "done")

	m.answer("Renamed.")

	assert.Equal(t, []string{"beds.go"}, m.lastTrace().GetFilesTouched())
}

func TestTurnEndKeepsATurnUnderOneMebibyteByCuttingItsActions(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Filter = plain{}
	m.message("Read everything.")
	for i := range 600 {
		m.tool("Read", map[string]any{"file_path": filepath.Join(m.folder, "f.go"), "n": i}, strings.Repeat("x", 4<<10))
	}

	m.answer("Read.")

	trace := m.lastTrace()
	assert.LessOrEqual(t, proto.Size(trace), 1<<20)
	assert.Len(t, trace.GetActions(), 600, "every action is kept, cut harder")
	assert.Equal(t, "Read.", trace.GetAnswer())
}

func TestTurnEndCutsTheMessagesOfTheTurn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Filter = plain{}
	m.message(strings.Repeat("log line\n", 300<<10))

	m.answer(strings.Repeat("answer line\n", 200<<10))

	trace := m.lastTrace()
	assert.LessOrEqual(t, len(trace.GetUserMessage()), capture.DefaultMessageBudget)
	assert.Contains(t, trace.GetUserMessage(), "bytes cut")
	assert.LessOrEqual(t, len(trace.GetAnswer()), capture.DefaultAnswerBudget)
	assert.True(t, strings.HasPrefix(trace.GetAnswer(), "answer line"))
}

func TestTurnEndDropsTheActionsOfTheMiddleOfATurnStillTooLarge(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Filter = plain{}
	m.message("Touch everything.")
	for i := range 6000 {
		m.tool("Write", map[string]any{"file_path": filepath.Join(m.folder, strings.Repeat("d", 100), "f"+strings.Repeat("0", i%7)+".go"), "i": i}, "done")
	}

	m.answer("Touched.")

	trace := m.lastTrace()
	assert.LessOrEqual(t, proto.Size(trace), 1<<20)
	assert.Less(t, len(trace.GetActions()), 6000)
	assert.Contains(t, trace.GetActions()[0].GetInput(), `"i":0`, "the first actions are kept")
	assert.Contains(t, trace.GetActions()[len(trace.GetActions())-1].GetInput(), `"i":5999`, "the last ones as well")
}

func TestTurnEndQueuesTheTurnWhileTheServerIsDown(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.down()
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	assert.Equal(t, 1, m.pending(session))
	m.up()
	m.message("fix it")

	m.answer("Fixed.")

	assert.Equal(t, []string{session + "/1", session + "/2"}, m.server.sent())
	assert.Zero(t, m.pending(session))
}

func TestTurnEndQueuesNothingWithoutATurn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)

	out := m.run("turn-end", m.event("Stop", nil))

	assert.Empty(t, out)
	assert.Zero(t, m.pending(session))
	assert.Empty(t, m.server.sent())
}

func TestTurnEndSendsTheLastTraceOfATurnTheAgentWentOnWith(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.down()
	m.message("Why does the planner skip the beds?")
	m.answer("Let me check.")
	m.turns--
	m.up()

	m.answer("Because they have no crop.")

	require.Len(t, m.server.submitted, 1)
	require.Len(t, m.server.submitted[0].GetTurns(), 1)
	assert.Equal(t, "Because they have no crop.", m.lastTrace().GetAnswer())
	assert.Zero(t, m.pending(session))
}

func TestTurnEndGoesOnWithoutATranscriptThatReads(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	require.NoError(t, os.Mkdir(m.transcript, 0o700))

	out := m.run("turn-end", m.event("Stop", nil))

	assert.Empty(t, out)
	assert.Contains(t, m.lastLine()["error"], "read the turn")
	assert.Zero(t, m.pending(session))
}

func TestTurnEndWithoutAQueueSendsNothing(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	require.NoError(t, os.WriteFile(m.home.Queue(), []byte("a file"), 0o600))

	m.answer("Because they have no crop.")

	assert.Empty(t, m.server.sent())
	assert.Contains(t, m.lastLine()["error"], "queue the turn")
}

func TestTheSendingStopsWhenTheServerCannotBeReached(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	other := m.other()
	other.enqueue(1, "")
	m.down()
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	assert.Equal(t, 1, m.pending(session))
	assert.Equal(t, 1, m.pending(other.session))
	sends := 0
	for _, line := range m.logLines() {
		if line["message"] == "send the queue" && line["session"] == session {
			sends++
		}
	}
	assert.Equal(t, 1, sends, "the queues after the first are not tried")
}

// hugeOutput is what a tool prints of a log of 2 MiB, a secret at each end.
var hugeOutput = githubToken + " " + strings.Repeat("log line of the planner\n", 2<<20/24) + " " + githubToken

// dumpLogs writes in the transcript a turn of 12 actions that each print hugeOutput.
func (m *machine) dumpLogs() {
	m.t.Helper()
	m.message("Dump the logs.")
	for i := range 12 {
		m.tool("Bash", map[string]any{"command": fmt.Sprintf("cat logs/%d.log", i)}, hugeOutput)
	}
}

func TestTurnEndQueuesATurnOfHugeOutputsRedactingThemOnlyOnceBound(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	filter := &widest{SecretFilter: patterns.New()}
	m.parts.Filter = filter
	m.dumpLogs()

	m.answer("Dumped.")

	// The redaction of megabytes would spend the budget of the hook: the filter reads only what
	// the bound keeps of each output, around its cut.
	assert.Less(t, filter.longest.Load(), int64(len(hugeOutput)/16), "the outputs are bound before their secrets are redacted")
	trace := m.lastTrace()
	require.Len(t, trace.GetActions(), 12)
	for _, a := range trace.GetActions() {
		assert.LessOrEqual(t, len(a.GetOutput()), capture.DefaultOutputBudget)
		assert.NotContains(t, a.GetOutput(), githubToken)
	}
}

func TestTurnEndTakesTheTimeOfItsHookForATurnWithoutTime(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.appendLine(map[string]any{"type": "user", "uuid": "u-1", "message": map[string]any{"role": "user", "content": "Why?"}})
	m.appendLine(map[string]any{"type": "assistant", "uuid": "a-1", "message": map[string]any{
		"model": "claude-opus-5", "id": "msg_a1", "role": "assistant", "content": []any{map[string]any{"type": "text", "text": "Because."}},
	}})

	m.run(agent.MomentTurnEnd, m.event("Stop", nil))

	trace := m.lastTrace()
	assert.Nil(t, trace.GetStartedAt())
	assert.Equal(t, now, trace.GetEndedAt().AsTime())
}

// invalidUTF8 is the agent of Claude Code whose turns hold bytes that are not UTF-8, as a tool may
// print them.
type invalidUTF8 struct{ agent.Agent }

func (a invalidUTF8) LastTurn(ctx context.Context, event agent.Event) (agent.Turn, error) {
	turn, err := a.Agent.LastTurn(ctx, event)
	turn.Message += " \xff"
	turn.Answer += " \xfe"
	for i := range turn.Actions {
		turn.Actions[i].Output += " \xff\xfe"
	}
	return turn, err //nolint:wrapcheck // the error of the agent, as it is
}

func TestTheTextsOfATurnThatAreNotUTF8AreSentValid(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Agent = invalidUTF8{m.parts.Agent}
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "cat beds.bin"}, "binary")

	m.answer("Because they have no crop.")

	require.Len(t, m.server.started, 1, "the recall starts")
	assert.Contains(t, m.server.started[0].GetMessage(), "\uFFFD")
	trace := m.lastTrace()
	assert.Contains(t, trace.GetUserMessage(), "\uFFFD")
	assert.Contains(t, trace.GetAnswer(), "\uFFFD")
	assert.Contains(t, trace.GetActions()[0].GetOutput(), "\uFFFD")
}
