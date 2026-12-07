// Package agenttest is the contract every implementation of agent.Agent passes: it reads the input
// of the hook of each moment and refuses what is not one, answers with added context only at the
// moments that take it, reads the last turn of a transcript, installs Remember in the settings of
// the user once, then puts them back byte for byte, and gives the plug of a host without writing
// anything.
package agenttest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
)

// Samples are what the contract gives an agent, in the agent's own formats.
type Samples struct {
	// Input returns the input of the hook of a moment, for a session whose transcript is the file
	// given.
	Input func(moment agent.Moment, transcript string) string
	// Transcript is a transcript of several turns whose last turn, read at the end of a turn with
	// the input of Input, is Turn, its answer the transcript's.
	Transcript string
	Turn       agent.Turn
	// Seed writes settings of the user's own in a home folder, which Setup keeps and Remove puts
	// back.
	Seed func(t *testing.T, home string)
	// Own are the files of the home folder, by their path under it, that the program of the agent
	// writes when Setup and Remove run it, and the folders it keeps its own files in: the contract
	// leaves them out of what it compares byte for byte.
	Own []string
}

// Run runs the contract against the agents newAgent makes, each in folders of its own.
func Run(t *testing.T, newAgent agent.New, samples Samples) {
	t.Helper()
	setup := func(t *testing.T) (agent.Agent, agent.Folders) {
		t.Helper()
		root := t.TempDir()
		folders := agent.Folders{Home: filepath.Join(root, "home"), State: filepath.Join(root, "state")}
		require.NoError(t, os.MkdirAll(folders.Home, 0o700))
		return newAgent(folders), folders
	}
	snapshot := func(t *testing.T, dir string) map[string]string {
		t.Helper()
		return snapshotOf(t, dir, samples.Own)
	}
	program := func(t *testing.T) string {
		t.Helper()
		return filepath.Join(t.TempDir(), "bin", "remember")
	}
	parse := func(t *testing.T, a agent.Agent, moment agent.Moment, transcript string) agent.Event {
		t.Helper()
		event, ok, err := a.Parse(t.Context(), moment, strings.NewReader(samples.Input(moment, transcript)))
		require.NoError(t, err, moment)
		require.True(t, ok, moment)
		return event
	}

	t.Run("it has a name", func(t *testing.T) {
		a, _ := setup(t)

		assert.NotEmpty(t, a.Name())
		assert.NotContains(t, a.Name(), " ")
	})

	t.Run("it reads the input of the hook of each moment", func(t *testing.T) {
		a, _ := setup(t)
		transcript := filepath.Join(t.TempDir(), "session.jsonl")

		for _, moment := range agent.Moments() {
			event := parse(t, a, moment, transcript)

			assert.Equal(t, moment, event.Moment)
			assert.NotEmpty(t, event.SessionID, moment)
			assert.Equal(t, transcript, event.Transcript, moment)
		}
	})

	t.Run("an input that is not one fails", func(t *testing.T) {
		a, _ := setup(t)

		for _, moment := range agent.Moments() {
			_, _, err := a.Parse(t.Context(), moment, strings.NewReader("not an input"))

			require.Error(t, err, moment)
		}
	})

	t.Run("an unknown moment is refused", func(t *testing.T) {
		a, _ := setup(t)

		_, _, err := a.Parse(t.Context(), agent.Moment("lunch"), strings.NewReader(samples.Input(agent.MomentAction, "")))

		require.ErrorIs(t, err, agent.ErrUnknownMoment)
	})

	t.Run("no context is no answer", func(t *testing.T) {
		a, _ := setup(t)

		for _, moment := range agent.Moments() {
			var out bytes.Buffer

			err := a.Answer(t.Context(), &out, parse(t, a, moment, ""), "")

			require.NoError(t, err, moment)
			assert.Empty(t, out.String(), moment)
		}
	})

	t.Run("context reaches the agent at the moments that take it", func(t *testing.T) {
		a, _ := setup(t)

		for _, moment := range agent.Moments() {
			var out bytes.Buffer

			err := a.Answer(t.Context(), &out, parse(t, a, moment, ""), "The tests of this project run with make test.")

			if moment.TakesContext() {
				require.NoError(t, err, moment)
				assert.Contains(t, out.String(), "The tests of this project run with make test.", moment)
			} else {
				require.ErrorIs(t, err, agent.ErrNoContext, moment)
				assert.Empty(t, out.String(), moment)
			}
		}
	})

	t.Run("it reads the last turn of a transcript", func(t *testing.T) {
		a, _ := setup(t)

		turn, err := a.LastTurn(t.Context(), parse(t, a, agent.MomentTurnEnd, written(t, samples.Transcript)))

		require.NoError(t, err)
		assert.Equal(t, samples.Turn, turn)
	})

	t.Run("the end of a session reads its last turn", func(t *testing.T) {
		a, _ := setup(t)

		turn, err := a.LastTurn(t.Context(), parse(t, a, agent.MomentSessionEnd, written(t, samples.Transcript)))

		require.NoError(t, err)
		assert.Equal(t, samples.Turn.ID, turn.ID)
		assert.Equal(t, samples.Turn.Index, turn.Index)
	})

	t.Run("a message of the user starts the turn after the last one", func(t *testing.T) {
		a, _ := setup(t)
		event := parse(t, a, agent.MomentUserMessage, written(t, samples.Transcript))
		last := samples.Turn
		earlier := append(slices.Clone(last.Earlier), last.Message)

		turn, err := a.LastTurn(t.Context(), event)

		require.NoError(t, err)
		assert.Equal(t, agent.Turn{
			ID:             event.TurnID,
			Index:          last.Index + 1,
			Message:        event.Message,
			Previous:       last.Message,
			PreviousAnswer: last.Answer,
			Earlier:        earlier[max(0, len(earlier)-agent.MaxEarlier):],
		}, turn)
	})

	t.Run("the first message of a session starts its first turn", func(t *testing.T) {
		a, _ := setup(t)
		event := parse(t, a, agent.MomentUserMessage, filepath.Join(t.TempDir(), "session.jsonl"))

		turn, err := a.LastTurn(t.Context(), event)

		require.NoError(t, err)
		assert.Equal(t, agent.Turn{ID: event.TurnID, Index: 1, Message: event.Message}, turn)
	})

	t.Run("a transcript without a turn has no last turn", func(t *testing.T) {
		a, _ := setup(t)

		_, err := a.LastTurn(t.Context(), parse(t, a, agent.MomentTurnEnd, written(t, "")))

		require.ErrorIs(t, err, agent.ErrNoTurn)
	})

	t.Run("a transcript that is not there fails at the end of a turn", func(t *testing.T) {
		a, _ := setup(t)

		_, err := a.LastTurn(t.Context(), parse(t, a, agent.MomentTurnEnd, filepath.Join(t.TempDir(), "gone.jsonl")))

		require.Error(t, err)
	})

	t.Run("setting up twice sets up once", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		options := agent.SetupOptions{Program: program(t)}

		first, err := a.Setup(t.Context(), options)
		require.NoError(t, err)
		installed := snapshot(t, folders.Home)
		second, err := a.Setup(t.Context(), options)
		require.NoError(t, err)

		assert.True(t, first.Changed())
		for _, file := range first.Files {
			assert.True(t, strings.HasPrefix(file, folders.Home), "%s is not in the home folder", file)
		}
		assert.False(t, second.Changed(), "it wrote %v again", second.Files)
		assert.Equal(t, installed, snapshot(t, folders.Home))
	})

	t.Run("setting up writes only in its folders", func(t *testing.T) {
		a, folders := setup(t)

		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)

		entries, err := os.ReadDir(filepath.Dir(folders.Home))
		require.NoError(t, err)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		assert.ElementsMatch(t, []string{"home", "state"}, names)
	})

	t.Run("removing puts the settings back", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		before := snapshot(t, folders.Home)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)

		first, err := a.Remove(t.Context())
		require.NoError(t, err)
		second, err := a.Remove(t.Context())
		require.NoError(t, err)

		assert.True(t, first.Changed())
		assert.Empty(t, first.Left, "the record says what the memory was")
		assert.False(t, second.Changed(), "it wrote %v again", second.Files)
		assert.Equal(t, before, snapshot(t, folders.Home))
	})

	t.Run("removing puts back settings it made from nothing", func(t *testing.T) {
		a, folders := setup(t)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)

		_, err = a.Remove(t.Context())
		require.NoError(t, err)

		assert.Empty(t, snapshot(t, folders.Home))
	})

	t.Run("setting up a program that moved replaces it", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		before := snapshot(t, folders.Home)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)

		moved, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)
		_, err = a.Remove(t.Context())
		require.NoError(t, err)

		assert.True(t, moved.Changed())
		assert.Equal(t, before, snapshot(t, folders.Home))
	})

	t.Run("removing what is not there changes nothing", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		before := snapshot(t, folders.Home)

		change, err := a.Remove(t.Context())

		require.NoError(t, err)
		assert.False(t, change.Changed())
		assert.Equal(t, before, snapshot(t, folders.Home))
	})

	t.Run("the status says what setting up installed", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		prog := program(t)
		before, err := a.Status(t.Context())
		require.NoError(t, err)
		_, err = a.Setup(t.Context(), agent.SetupOptions{Program: prog})
		require.NoError(t, err)

		after, err := a.Status(t.Context())
		require.NoError(t, err)

		assert.False(t, before.SetUp())
		assert.NotEmpty(t, before.Missing)
		assert.True(t, after.SetUp(), "%+v", after)
		assert.Empty(t, after.Missing)
		assert.False(t, after.Outdated)
		assert.True(t, after.Server)
		assert.True(t, after.MemoryOff)
		assert.False(t, after.MemoryOutdated)
		assert.Equal(t, []string{prog}, after.Programs)
		for _, file := range after.Files {
			assert.True(t, strings.HasPrefix(file, folders.Home), "%s is not in the home folder", file)
		}
	})

	t.Run("the status says what removing took away", func(t *testing.T) {
		a, _ := setup(t)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)
		_, err = a.Remove(t.Context())
		require.NoError(t, err)

		status, err := a.Status(t.Context())

		require.NoError(t, err)
		assert.False(t, status.Server)
		assert.Empty(t, status.Programs)
		assert.NotEmpty(t, status.Missing)
	})

	t.Run("the status writes nothing", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: program(t)})
		require.NoError(t, err)
		root := filepath.Dir(folders.Home)
		before := snapshotOf(t, root, nil)

		_, err = a.Status(t.Context())

		require.NoError(t, err)
		assert.Equal(t, before, snapshotOf(t, root, nil))
	})

	t.Run("a program that is not absolute is refused", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		before := snapshot(t, folders.Home)

		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: "remember"})
		_, plugErr := a.Plug(t.Context(), agent.PlugOptions{Program: "remember"})

		require.ErrorIs(t, err, agent.ErrInvalidProgram)
		require.ErrorIs(t, plugErr, agent.ErrInvalidProgram)
		assert.Equal(t, before, snapshot(t, folders.Home))
	})

	t.Run("the plug runs the program and writes nothing", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		prog := program(t)
		root := filepath.Dir(folders.Home)
		before := snapshotOf(t, root, nil)

		plug, err := a.Plug(t.Context(), agent.PlugOptions{Program: prog})

		require.NoError(t, err)
		assert.False(t, plug.Present, "the settings of the user do not run Remember")
		for name, value := range map[string][]byte{"hooks": plug.Hooks, "servers": plug.Servers} {
			assert.True(t, json.Valid(value), "%s: %s", name, value)
			assert.Contains(t, string(value), prog, name)
		}
		assert.NotEmpty(t, plug.Env, "the agent's own memory is off")
		assert.NotEmpty(t, plug.Minimum, "the oldest version of the agent it runs in")
		assert.Equal(t, before, snapshotOf(t, root, nil))
	})

	t.Run("the plug is present where setting up installed Remember", func(t *testing.T) {
		a, folders := setup(t)
		samples.Seed(t, folders.Home)
		prog := program(t)
		_, err := a.Setup(t.Context(), agent.SetupOptions{Program: prog})
		require.NoError(t, err)

		set, err := a.Plug(t.Context(), agent.PlugOptions{Program: prog})
		require.NoError(t, err)
		_, err = a.Remove(t.Context())
		require.NoError(t, err)
		removed, err := a.Plug(t.Context(), agent.PlugOptions{Program: prog})
		require.NoError(t, err)

		assert.True(t, set.Present)
		assert.False(t, removed.Present)
		assert.Equal(t, set.Hooks, removed.Hooks, "the plug does not depend on the settings")
	})
}

// written writes a transcript into a file of its own, and returns its path.
func written(t *testing.T, transcript string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(transcript), 0o600))
	return path
}

// snapshotOf returns the files under a folder and what each holds, by their path under it, but
// for those of left out and under them.
func snapshotOf(t *testing.T, dir string, left []string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if slices.Contains(left, path) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(root, path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		files[path] = string(data)
		return nil
	})
	require.NoError(t, err)
	return files
}
