package hook

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/project"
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
