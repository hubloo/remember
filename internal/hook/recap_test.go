package hook_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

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

func TestSessionStartGivesAFarServerTheTimeOfANewConnection(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.keepStale(now.Add(-time.Hour))
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	m.parts.Budgets = hook.Budgets{}
	m.server.slow(0, 1600*time.Millisecond)

	assert.Equal(t, recapText, m.start(), "the server's recap, past 1.5 s and within the 3 s of the budget")
}
