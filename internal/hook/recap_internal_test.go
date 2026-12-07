package hook

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestAgeReadsAsAPersonSaysIt(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		-time.Hour:         "less than a minute",
		30 * time.Second:   "less than a minute",
		12 * time.Minute:   "12 min",
		3 * time.Hour:      "3 h",
		47 * time.Hour:     "47 h",
		4 * 24 * time.Hour: "4 days",
	} {
		assert.Equal(t, want, age(d), d)
	}
}

// goProject is the project of the recaps of the tests.
var goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

// recapAt is a recap the server began to build at built.
func recapAt(built time.Time) keptRecap {
	return keptRecap{Text: "- Built at " + built.Format(time.RFC3339Nano) + ".  #12\n", BuiltAt: built, KeptAt: built}
}

func TestARecapWaitsForTheLockOfTheFolderToBeKept(t *testing.T) {
	t.Parallel()
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
	require.NoError(t, makePrivateDir(h.recaps))
	unlock, err := lock(t.Context(), filepath.Join(h.recaps, lockFile))
	require.NoError(t, err)
	given, cancel := context.WithCancel(t.Context())
	cancel()

	err = h.keepRecap(given, goProject, recapAt(time.Now()))

	require.ErrorIs(t, err, context.Canceled, "another hook holds the lock")
	_, err = os.Stat(h.recapPath(goProject))
	require.ErrorIs(t, err, fs.ErrNotExist, "nothing is written without the lock")
	unlock()
	require.NoError(t, h.keepRecap(given, goProject, recapAt(time.Now())), "the lock free, it is taken at once")
}

func TestTheHooksThatKeepARecapAtOnceLeaveTheLastBuilt(t *testing.T) {
	t.Parallel()
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
	base := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	const hooks = 16
	for round := range 20 {
		last := base.Add(time.Duration(round*hooks+hooks-1) * time.Millisecond)
		var wg sync.WaitGroup
		for i := range hooks {
			wg.Go(func() {
				// The hooks start out of the order of their answers: 7 and 16 share no divisor.
				built := base.Add(time.Duration(round*hooks+i*7%hooks) * time.Millisecond)
				err := h.keepRecap(t.Context(), goProject, recapAt(built))
				if err != nil {
					assert.ErrorIs(t, err, errBuiltBefore)
				}
			})
		}
		wg.Wait()

		kept, err := h.readRecap(h.recapPath(goProject))
		require.NoError(t, err)
		require.Equal(t, recapAt(last), kept, "round %d", round)
	}
}

// only names the record id alone.
func only(id uint64) func(uint64) bool {
	return func(other uint64) bool { return other == id }
}

func TestStrikeLinesLeavesOutTheLinesOfTheRecordAndTheSectionsTheyEmpty(t *testing.T) {
	t.Parallel()
	const recap = "# Memory (Remember)\n\n## How to use this memory\n- Fetch details with `get 88123 91002`.\n\n" +
		"## The user\n- Prefers small commits.  #1204\n\n" +
		"## This project\n- The service listens on a Unix socket only.  #88123\n- Pairing waits for a code.  #881234\n\n" +
		"## Open threads\n- Pairing behind the VPN: the join fails. (laptop, 3 Dec)  #88123\n"
	for _, c := range []struct {
		name string
		id   uint64
		want string
	}{
		{
			name: "a record of no line",
			id:   7,
			want: recap,
		},
		{
			name: "a line in a section of several, and a section it alone was in",
			id:   88123,
			want: "# Memory (Remember)\n\n## How to use this memory\n- Fetch details with `get 88123 91002`.\n\n" +
				"## The user\n- Prefers small commits.  #1204\n\n" +
				"## This project\n- Pairing waits for a code.  #881234\n",
		},
		{
			name: "the first section",
			id:   1204,
			want: "# Memory (Remember)\n\n## How to use this memory\n- Fetch details with `get 88123 91002`.\n\n" +
				"## This project\n- The service listens on a Unix socket only.  #88123\n- Pairing waits for a code.  #881234\n\n" +
				"## Open threads\n- Pairing behind the VPN: the join fails. (laptop, 3 Dec)  #88123\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, struck := strikeLines(recap, only(c.id))

			assert.Equal(t, c.want, text)
			assert.Equal(t, c.want != recap, struck)
		})
	}
	text, struck := strikeLines("# Memory (Remember)\n\n## How to use this memory\n- Search first.\n\n## The user\n- Prefers small commits.  #1204\n", only(1204))
	assert.True(t, struck)
	assert.Empty(t, text, "no line of memory left, as the server answers a memory with none")
}

func TestForgettingARecordLeavesARecapKeptThatDoesNotReadAsItIs(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: t.TempDir()}
	h := New(Parts{Home: home})
	require.NoError(t, h.keepRecap(t.Context(), goProject, recapAt(time.Now())))
	require.NoError(t, os.WriteFile(h.recapPath(goProject), []byte("{not json"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(h.recaps, "notes.txt"), []byte("- A note.  #12\n"), 0o600))

	err := ForgetRecord(t.Context(), home, 12)

	require.ErrorContains(t, err, "forget the record in the recaps kept")
	data, err := os.ReadFile(h.recapPath(goProject))
	require.NoError(t, err)
	assert.Equal(t, "{not json", string(data))
}

// clock is a clock the tests move.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) move(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestTheTombstonesOfTheRecordsForgottenGoOnceTheirLifeIsOver(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)}
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}, Now: c.read})
	require.NoError(t, h.forget(t.Context(), 12))
	c.move(tombstoneLife)

	buried, err := h.readTombstones()
	require.NoError(t, err)
	assert.False(t, buried.holds(12), "past its life, the tombstone strikes nothing")
	require.NoError(t, h.keepRecap(t.Context(), goProject, recapAt(c.read())))
	kept, err := h.readRecap(h.recapPath(goProject))
	require.NoError(t, err)
	assert.Contains(t, kept.Text, "#12")

	require.NoError(t, h.forget(t.Context(), 13))
	data, err := os.ReadFile(h.forgotten)
	require.NoError(t, err)
	var left map[string]time.Time
	require.NoError(t, json.Unmarshal(data, &left))
	assert.Equal(t, map[string]time.Time{"13": c.read()}, left, "a forget lets go of the tombstones past their life")
}

func TestATombstoneStrikesTheAnswersKeptAfterTheForget(t *testing.T) {
	t.Parallel()
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
	require.NoError(t, h.forget(t.Context(), 12))
	require.NoError(t, h.updateState(t.Context(), session, func(s *state) bool {
		s.Turn, s.Recalls = 1, []pendingRecall{{Turn: 1, Far: true}}
		return true
	}))

	require.NoError(t, h.keepRecap(t.Context(), goProject, recapAt(time.Now())))
	require.NoError(t, h.keepAnswer(t.Context(), session, 1, &rememberv1.GetRecallResponse{
		State: rememberv1.RecallState_RECALL_STATE_READY, Items: []*rememberv1.RecallItem{{Id: 12}},
	}))

	kept, err := h.readRecap(h.recapPath(goProject))
	require.NoError(t, err)
	assert.Empty(t, kept.Text, "the recap of the record alone, left without a line")
	s, err := h.readState(session)
	require.NoError(t, err)
	require.Len(t, s.Recalls, 1)
	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_EMPTY, answerOf(s.Recalls[0]).GetState())
}

func TestTombstonesThatDoNotReadKeepNoRecapUntilTheirLifeIsOver(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Now()}
	h := New(Parts{Home: config.Home{Dir: t.TempDir()}, Now: c.read})
	require.NoError(t, makePrivateDir(filepath.Dir(h.forgotten)))
	require.NoError(t, os.WriteFile(h.forgotten, []byte("{not json"), 0o600))

	require.ErrorContains(t, h.keepRecap(t.Context(), goProject, recapAt(c.read())), "read the records forgotten")
	c.move(tombstoneLife + time.Minute)
	require.NoError(t, h.keepRecap(t.Context(), goProject, recapAt(c.read())), "every tombstone they held is gone")
	require.NoError(t, h.forget(t.Context(), 13))
	buried, err := h.readTombstones()
	require.NoError(t, err)
	assert.True(t, buried.holds(13), "a forget writes them again")
}

func TestAForgetStrikesTheRecapOfAProjectKeptAsItBegins(t *testing.T) {
	t.Parallel()
	for round := range 100 {
		h := New(Parts{Home: config.Home{Dir: t.TempDir()}})
		p := project.Project{Key: "github.com/golang/go" + strconv.Itoa(round)}
		var wg sync.WaitGroup
		wg.Go(func() { assert.NoError(t, h.keepRecap(t.Context(), p, recapAt(time.Now()))) })
		wg.Go(func() { assert.NoError(t, h.forget(t.Context(), 12)) })
		wg.Wait()

		kept, err := h.readRecap(h.recapPath(p))
		require.NoError(t, err)
		require.NotContains(t, kept.Text, "#12", "round %d", round)
	}
}
