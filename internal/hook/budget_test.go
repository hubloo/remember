package hook_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// queued returns the traces the queue of session holds.
func (m *machine) queued(session string) []*rememberv1.TurnTrace {
	m.t.Helper()
	batch, err := m.queue.Pending(context.Background(), session)
	require.NoError(m.t, err)
	var traces []*rememberv1.TurnTrace
	for _, record := range batch.Records {
		if len(record) > 0 && record[0] == 't' {
			trace := &rememberv1.TurnTrace{}
			require.NoError(m.t, protojson.Unmarshal(record[1:], trace))
			traces = append(traces, trace)
		}
	}
	return traces
}

// bearer starts the made-up token of each request of authLog.
var bearer = "Kx9" + strings.Repeat("Q4m", 10)

// authLog is the log of the logins of a service, 30 KB of JSON whose every entry names the bearer
// token of its request.
func authLog(file int) string {
	type entry struct {
		Time          string `json:"time"`
		Level         string `json:"level"`
		Event         string `json:"event"`
		User          string `json:"user"`
		Authorization string `json:"authorization"`
		Message       string `json:"message"`
	}
	entries := make([]entry, 120)
	for i := range entries {
		entries[i] = entry{
			Time: "2026-12-05T09:30:00Z", Level: "info", Event: "auth.token.refresh", User: fmt.Sprintf("user-%04d", i),
			Authorization: fmt.Sprintf("Bearer %s%02d%04d", bearer, file, i),
			Message:       "the session key was rotated and the password policy checked",
		}
	}
	data, err := json.MarshalIndent(map[string]any{"entries": entries}, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(data)
}

// heavyActions is how many reads of a log of logins heavyTurn writes, and stalled how many of the
// last of them the filter holds.
const (
	heavyActions = 40
	stalled      = 20
)

// heavyTurn writes a turn of heavyActions reads of a log of logins, which the user interrupted.
// The filter of m holds the last stalled of them until the test ends: the budget of the hook that
// cleans the turn runs out at the first of those by construction, however fast the machine cleans
// the others.
func (m *machine) heavyTurn(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	m.parts.Filter = stalling{SecretFilter: patterns.New(), release: release}
	m.message("Why do the logins fail?")
	for i := range heavyActions {
		log := "auth"
		if i >= heavyActions-stalled {
			log = "stall"
		}
		m.tool("Bash", map[string]any{"command": fmt.Sprintf("cat logs/%s-%02d.json", log, i)}, authLog(i))
	}
	m.interrupt()
}

// assertStalledDropped asserts that the actions of a heavyTurn the filter held went dropped.
func assertStalledDropped(t *testing.T, actions []*rememberv1.Action) {
	t.Helper()
	for _, a := range actions[heavyActions-stalled:] {
		assert.Equal(t, "[dropped a text the hook had no time to clean]", a.GetInput())
		assert.Equal(t, "[dropped a text the hook had no time to clean]", a.GetOutput())
	}
}

func TestTheEndOfASessionQueuesAHeavyTurnTheUserInterruptedWithinItsBudget(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Budgets = hook.Budgets{}
	m.heavyTurn(t)
	m.flush()
	m.down()

	began := time.Now()
	m.end("prompt_input_exit")

	assert.Less(t, time.Since(began), 1500*time.Millisecond, "within the 1.5 s the agent gives the end of a session it waits for")
	traces := m.queued(session)
	require.Len(t, traces, 1, "the turn is queued")
	require.Len(t, traces[0].GetActions(), heavyActions)
	data, err := proto.Marshal(traces[0])
	require.NoError(t, err)
	assert.NotContains(t, string(data), bearer)
	assertStalledDropped(t, traces[0].GetActions())
}

// stalling is the filter of the patterns but for a text that holds stall, which it redacts once the
// test ends, as a text far too long for the budget of its hook.
type stalling struct {
	capture.SecretFilter
	release chan struct{}
}

func (s stalling) Redact(text string) string {
	if strings.Contains(text, "stall") {
		<-s.release
	}
	return s.SecretFilter.Redact(text)
}

func TestATextTheHookHasNoTimeToCleanIsDroppedRatherThanSent(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	m.parts.Filter = stalling{SecretFilter: patterns.New(), release: release}
	m.message("Why does the planner skip the beds?")
	m.tool("Bash", map[string]any{"command": "cat beds.log"}, "stall at "+githubToken)
	m.tool("Bash", map[string]any{"command": "ls"}, "beds.go")
	m.parts.Budgets.Hook = time.Second
	m.down()

	m.answer("Because they have no crop.")

	traces := m.queued(session)
	require.Len(t, traces, 1, "the turn is queued")
	trace := traces[0]
	assert.Equal(t, "Why does the planner skip the beds?", trace.GetUserMessage())
	assert.Equal(t, "Because they have no crop.", trace.GetAnswer())
	require.Len(t, trace.GetActions(), 2)
	for _, a := range trace.GetActions() {
		assert.Equal(t, "Bash", a.GetTool())
		assert.Equal(t, "[dropped a text the hook had no time to clean]", a.GetInput())
		assert.Equal(t, "[dropped a text the hook had no time to clean]", a.GetOutput())
	}
}

// slow is the filter of the patterns, but for a text that holds word, which it takes long to redact.
type slow struct {
	capture.SecretFilter
	word string
}

func (s slow) Redact(text string) string {
	if strings.Contains(text, s.word) {
		time.Sleep(3 * time.Second)
	}
	return s.SecretFilter.Redact(text)
}

func TestANameTheHookHasNoTimeToCleanIsDroppedRatherThanSent(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Filter = slow{SecretFilter: patterns.New(), word: "stall"}
	m.message("Why does the planner skip the beds?")
	m.tool("mcp__stall__list_issues", map[string]any{"repo": "golang/go"}, "[]")
	m.tool("Edit", map[string]any{"file_path": filepath.Join(m.folder, "stall.go"), "old_string": "a", "new_string": "b"}, "ok")
	m.parts.Budgets.Hook = time.Second
	m.down()

	m.answer("Because they have no crop.")

	traces := m.queued(session)
	require.Len(t, traces, 1, "the turn is queued")
	require.Len(t, traces[0].GetActions(), 2)
	assert.Equal(t, "[dropped a text the hook had no time to clean]", traces[0].GetActions()[0].GetTool())
	assert.Empty(t, traces[0].GetFilesTouched())
}

func TestTheHookOfAMessageQueuesAHeavyTurnTheUserInterruptedWithinABudgetOfItsOwn(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.heavyTurn(t)
	m.parts.Budgets.Hook = 2 * time.Second
	m.parts.Budgets.Interrupted = 300 * time.Millisecond

	began := time.Now()
	m.keepTurn(m.prompt("Look at the tests instead.", "p-2"))
	took := time.Since(began)
	m.written("Look at the tests instead.", "p-2")
	m.answer("They pass.")

	assert.Less(t, took, m.parts.Budgets.Hook, "the hook the user waits for cleans the turn interrupted within a budget short of its own")
	assert.Equal(t, []string{session + "/1", session + "/2"}, m.server.sent(), "the turn interrupted is queued before the next")
	m.sentNone(bearer)
	turns := m.server.submitted[0].GetTurns()
	require.NotEmpty(t, turns)
	require.Len(t, turns[0].GetActions(), heavyActions, "the turn interrupted")
	assertStalledDropped(t, turns[0].GetActions())
}

func TestAMessageTheHookHasNoTimeToCleanGoesEmptyToItsRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Filter = slow{SecretFilter: patterns.New(), word: "stall"}
	m.parts.Budgets.Async = 300 * time.Millisecond
	m.server.answerRecall(1, ready)

	assert.Empty(t, <-m.recall(m.local("Why does the planner stall on the beds?", "p-1")))

	m.server.mu.Lock()
	defer m.server.mu.Unlock()
	require.Len(t, m.server.started, 1, "the recall starts all the same")
	assert.Empty(t, m.server.started[0].GetMessage(), "within the budget of its start, not of the watch")
}
