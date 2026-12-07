package hook_test

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

const recapText = "# Memory (Remember)\n\n## This project\n- The service listens on a Unix socket only.  #88123\n"

func TestSessionStartPrintsTheRecapOfTheProject(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})

	added := m.start()

	assert.Equal(t, recapText, added)
	require.Len(t, m.server.recapAsked, 1)
	assert.Equal(t, "github.com/golang/go", m.server.recapAsked[0].GetProject().GetKey())
	assert.Equal(t, "github.com/golang", m.server.recapAsked[0].GetProject().GetOrganization())
	assert.Equal(t, "go", m.server.recapAsked[0].GetProject().GetName())
}

func TestSessionStartKeepsTheRecapForItsOwnerAlone(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})

	m.start()

	kept, err := filepath.Glob(filepath.Join(m.home.Recaps(), "*.json"))
	require.NoError(t, err)
	require.Len(t, kept, 1)
	info, err := os.Stat(kept[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(m.home.Recaps())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
}

func TestSessionStartPrintsTheRecapKeptWithItsAgeWhenTheServerIsLate(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now.Add(-3 * time.Hour))})
	m.start()
	m.server.holdRoute("recap", true)
	m.parts.Budgets.Recap = 200 * time.Millisecond

	began := time.Now()
	added := m.start()

	assert.Less(t, time.Since(began), m.parts.Budgets.Hook, "the hook waits for the budget of the recap alone, not of the hook")
	assert.Equal(t, "# Memory (Remember)\n_Cached 3 h ago: the memory server did not answer in time._\n\n## This project\n- The service listens on a Unix socket only.  #88123\n", added)
}

func TestSessionStartPrintsTheRecapKeptWhenTheServerIsDown(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now.Add(-50 * time.Hour))})
	m.start()
	require.NoError(t, os.Remove(m.home.Socket()))

	added := m.start()

	assert.Contains(t, added, "_Cached 2 days ago: the memory server did not answer in time._")
	assert.Contains(t, added, "#88123")
}

func TestSessionStartPrintsNothingWithoutServerNorRecapKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	require.NoError(t, os.Remove(m.home.Socket()))

	assert.Empty(t, m.run("session-start", m.event("SessionStart", nil)))
}

func TestSessionStartKeepsTheRecapOfEachProjectApart(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.start()
	m.projects.p.Key = "folder:notes"
	m.folder = filepath.Join(m.userHome, "notes")
	require.NoError(t, os.Remove(m.home.Socket()))

	assert.Empty(t, m.start(), "the recap of another project is not this one's")
}

func TestSessionStartPrintsNothingForAnEmptyRecap(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{BuiltAt: timestamppb.New(now)})
	assert.Empty(t, m.start())

	require.NoError(t, os.Remove(m.home.Socket()))
	assert.Empty(t, m.start(), "an empty recap kept prints nothing either")
}

func TestSessionStartTakesTheAgeOfARecapWithoutDateFromItsArrival(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: "- A line without a heading.  #12\n"})
	m.start()
	require.NoError(t, os.Remove(m.home.Socket()))

	added := m.start()

	assert.Equal(t, "_Cached less than a minute ago: the memory server did not answer in time._\n\n- A line without a heading.  #12\n", added)
}

func TestSessionStartIgnoresARecapKeptThatDoesNotRead(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.start()
	kept, err := filepath.Glob(filepath.Join(m.home.Recaps(), "*.json"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(kept[0], []byte("{not json"), 0o600))
	require.NoError(t, os.Remove(m.home.Socket()))

	assert.Empty(t, m.start())
}

// staleRecap is a recap of the project that names a fact forgotten since.
const staleRecap = "# Memory (Remember)\n\n## This project\n- The service listens on a TCP port.  #87001\n"

// keepStale makes m keep staleRecap, built at built, as a start of a session that reached the
// server keeps it.
func (m *machine) keepStale(built time.Time) {
	m.t.Helper()
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: staleRecap, BuiltAt: timestamppb.New(built)})
	require.Equal(m.t, staleRecap, m.start())
}

// startAway runs the start of another session of the project of m while its server is down, and
// returns the recap it prints.
func (m *machine) startAway() string {
	m.t.Helper()
	m.down()
	return m.other().start()
}

func TestSessionStartGivesAFarServerTheTimeOfANewConnection(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-time.Hour))
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.parts.Budgets = hook.Budgets{}
	m.server.slow(0, 1600*time.Millisecond)

	assert.Equal(t, recapText, m.start(), "the server's recap, past 1.5 s and within the 3 s of the budget")
}

func TestTurnEndKeepsTheRecapOfTheProjectForTheNextSession(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-time.Hour))
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	require.Len(t, m.server.recapAsked, 2)
	assert.Equal(t, garden.Key, m.server.recapAsked[1].GetProject().GetKey())
	assert.Equal(t, "refreshed", lastHook(m)["recap"])
	assert.Equal(t, "# Memory (Remember)\n_Cached less than a minute ago: the memory server did not answer in time._\n\n## This project\n- The service listens on a Unix socket only.  #88123\n", m.startAway())
}

func TestTurnEndWhoseRecapFailsKeepsTheRecapKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-3 * time.Hour))
	m.server.answerRecap(nil)
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	assert.Equal(t, []string{session + "/1"}, m.server.sent(), "the turn is sent all the same")
	assert.Zero(t, m.pending(session))
	last := lastHook(m)
	assert.Equal(t, "info", last["level"], "the hook succeeds")
	assert.NotContains(t, last, "recap")
	assert.Contains(t, m.logs.String(), "refresh the recap")
	added := m.startAway()
	assert.Contains(t, added, "_Cached 3 h ago: the memory server did not answer in time._")
	assert.Contains(t, added, "#87001")
}

func TestTurnEndGivesUpTheRecapTheServerHoldsWithinItsBudget(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-3 * time.Hour))
	m.message("Why does the planner skip the beds?")
	m.server.holdRoute("recap", true)
	m.parts.Budgets.Recap = 200 * time.Millisecond

	began := time.Now()
	m.answer("Because they have no crop.")

	assert.Less(t, time.Since(began), m.parts.Budgets.Hook, "the hook waits for the budget of the recap alone, not of the hook")
	assert.Equal(t, []string{session + "/1"}, m.server.sent())
	assert.Equal(t, "info", lastHook(m)["level"], "the hook succeeds")
	assert.Contains(t, m.startAway(), "#87001", "the recap kept stays")
}

func TestTurnEndAsksForNoRecapWhenTheServerFailsItsTurns(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerTurns(func(*rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, int) {
		return nil, http.StatusInternalServerError
	})
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	assert.Empty(t, m.server.recapAsked)
	assert.Equal(t, 1, m.pending(session))
}

func TestTurnEndKeepsAnEmptyRecapInPlaceOfTheOneKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-time.Hour))
	m.server.answerRecap(&rememberv1.GetRecapResponse{BuiltAt: timestamppb.New(now)})
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	assert.Empty(t, m.startAway(), "the fact forgotten since does not come back from the recap kept")
}

func TestARecapBuiltBeforeTheOneKeptLeavesItInPlace(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.start()
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: staleRecap, BuiltAt: timestamppb.New(now.Add(-30 * time.Second))})
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	require.Len(t, m.server.recapAsked, 2)
	assert.NotContains(t, lastHook(m), "recap", "the recap kept is not refreshed")
	assert.Contains(t, m.logs.String(), "BUILT_BEFORE_KEPT", "the hook says why")
	added := m.startAway()
	assert.Contains(t, added, "#88123")
	assert.NotContains(t, added, "#87001", "the answer built before brings back nothing the one kept left out")
}

func TestARecapKeptStampedFarAheadGivesWayToTheAnswerOfTheServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(24 * time.Hour))
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.message("Why does the planner skip the beds?")

	m.answer("Because they have no crop.")

	assert.Equal(t, "refreshed", lastHook(m)["recap"], "a clock set back since, which no hook could hold an answer for")
	added := m.startAway()
	assert.Contains(t, added, "#88123")
	assert.NotContains(t, added, "#87001")
}

func TestARecapStampedAheadOfTheMachineTakesItsAgeFromWhenItWasKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.parts.Now = func() time.Time { return now.Add(-3 * time.Hour) }
	m.keepStale(now.Add(time.Hour))
	m.parts.Now = func() time.Time { return now }

	added := m.startAway()

	assert.Contains(t, added, "_Cached 3 h ago: the memory server did not answer in time._", "never an age below nothing")
	assert.Contains(t, added, "#87001")
}

// stateless writes the state of the session of m without its project, as a state an older
// remember wrote.
func (m *machine) stateless() {
	m.t.Helper()
	require.NoError(m.t, os.WriteFile(m.statePath(), []byte(`{"turn":1,"queued":1}`), 0o600))
}

func TestSessionEndKeepsTheRecapOfTheProject(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-time.Hour))
	m.message("Why does the planner skip the beds?")
	m.answer("Because they have no crop.")
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.stateless()

	m.end("prompt_input_exit")

	require.Len(t, m.server.ended, 1)
	assert.Equal(t, garden.Key, m.server.ended[0].GetProject().GetKey())
	assert.Equal(t, "refreshed", lastHook(m)["recap"])
	_, err := os.Stat(m.statePath())
	require.ErrorIs(t, err, fs.ErrNotExist, "the project is told before the state is forgotten, which it would write back")
	added := m.startAway()
	assert.Contains(t, added, "#88123")
	assert.NotContains(t, added, "#87001")
}

func TestTurnEndWritesNoStateOfASessionThatEndsWhileItSends(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("Why does the planner skip the beds?")
	sending := m.server.gateRoute("turns")

	written := m.answering("Because they have no crop.")
	sending.waitArrived(t)
	require.NoError(t, os.Remove(m.statePath()), "the end of the session forgets the state")
	close(sending.open)

	assert.Empty(t, <-written)
	_, err := os.Stat(m.statePath())
	require.ErrorIs(t, err, fs.ErrNotExist, "the state of the session ended stays forgotten")
	require.Len(t, m.server.recapAsked, 1)
	assert.Equal(t, garden.Key, m.server.recapAsked[0].GetProject().GetKey(), "the recap of the project the turn was queued in")
}

// twoLines is a recap of two facts of the project.
const twoLines = "# Memory (Remember)\n\n## The user\n- Prefers small commits.  #1204\n\n## This project\n" +
	"- The service listens on a Unix socket only.  #88123\n"

func TestARecordForgottenOnTheMachineIsStruckFromTheRecapsKept(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: twoLines, BuiltAt: timestamppb.New(now)})
	m.start()

	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 88123))

	assert.Equal(t, "# Memory (Remember)\n_Cached less than a minute ago: the memory server did not answer in time._\n\n"+
		"## The user\n- Prefers small commits.  #1204\n", m.startAway(), "without the line, nor its section left empty")
}

func TestARecapLeftWithoutALineOfMemoryIsEmpty(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.start()

	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 88123))

	assert.Empty(t, m.startAway())
}

func TestARecapInFlightAsTheRecordIsForgottenKeepsNothingOfIt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	// The forget reads the clock of the machine, as the hooks do.
	m.parts.Now = time.Now
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: twoLines, BuiltAt: timestamppb.New(now)})
	m.start()
	m.message("Why does the planner skip the beds?")
	reading := m.server.gateRoute("recap")

	written := m.answering("Because they have no crop.")
	reading.waitArrived(t)
	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 88123))
	close(reading.open)

	assert.Empty(t, <-written)
	assert.Equal(t, "refreshed", lastHook(m)["recap"])
	added := m.startAway()
	assert.NotContains(t, added, "#88123", "the server read the record before its forget")
	assert.Contains(t, added, "#1204")
}

func TestAStartWhoseRecapArrivesAfterTheForgetPrintsAndKeepsNothingOfIt(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	// The forget reads the clock of the machine, as the hooks do.
	m.parts.Now = time.Now
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: twoLines, BuiltAt: timestamppb.New(now)})
	reading := m.server.gateRoute("recap")

	written := m.aside(m.parts, agent.MomentSessionStart, m.event("SessionStart", map[string]any{"source": "startup"}))
	reading.waitArrived(t)
	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 88123))
	close(reading.open)

	assert.Equal(t, "# Memory (Remember)\n\n## The user\n- Prefers small commits.  #1204\n", addedContext(t, <-written))
	added := m.startAway()
	assert.NotContains(t, added, "#88123")
	assert.Contains(t, added, "#1204")
}

func TestAnActionDeliversNothingOfARecordForgottenFromTheMachine(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	// The forget reads the clock of the machine, as the hooks do.
	m.parts.Now = time.Now
	two, ok := proto.Clone(ready).(*rememberv1.GetRecallResponse)
	require.True(t, ok)
	two.Items = append(two.Items, &rememberv1.RecallItem{Id: 91003, FirstLine: "The beds of the tests all have a crop."})
	m.server.answerRecall(1, two)
	m.message("Why does the planner skip the beds?")

	require.NoError(t, hook.ForgetRecord(t.Context(), m.home, 91002))

	block := m.action()
	assert.NotContains(t, block, "#91002", "the server read the record before its forget")
	assert.Contains(t, block, "#91003")
}
