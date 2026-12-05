package hook_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/hook"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// weekLater makes the clock of m a month ahead, so that every file the test writes is a state left
// for weeks, and returns the folder of the states.
func (m *machine) weekLater() string {
	m.t.Helper()
	later := time.Now().Add(30 * 24 * time.Hour)
	m.parts.Now = func() time.Time { return later }
	states := filepath.Join(m.home.ClientDir(), "sessions")
	require.NoError(m.t, os.MkdirAll(states, 0o700))
	return states
}

// writeFile writes a file of the folder of the states.
func writeFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
}

func TestSessionStartForgetsTheStatesLeftForAWeek(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	states := m.weekLater()
	old := filepath.Join(states, otherSession+".json")
	temp := filepath.Join(states, ".tmp-1234")
	fresh := filepath.Join(states, "0b7e2a52-9d1c-4f3e-8a6b-2c4d6e8f0a1b.json")
	for _, path := range []string{old, temp, fresh, filepath.Join(states, ".lock"), filepath.Join(m.home.Dir, "target.json")} {
		writeFile(t, path)
	}
	require.NoError(t, os.Chtimes(fresh, time.Time{}, m.parts.Now().Add(-6*24*time.Hour)))
	require.NoError(t, os.Symlink(filepath.Join(m.home.Dir, "target.json"), filepath.Join(states, "link.json")))
	require.NoError(t, os.Mkdir(filepath.Join(states, "folder.json"), 0o700))

	m.start()

	for _, gone := range []string{old, temp} {
		assert.NoFileExists(t, gone)
	}
	for _, kept := range []string{fresh, filepath.Join(states, session+".json"), filepath.Join(states, ".lock"), filepath.Join(m.home.Dir, "target.json")} {
		assert.FileExists(t, kept)
	}
	_, err := os.Lstat(filepath.Join(states, "link.json"))
	require.NoError(t, err, "a link is never followed nor removed")
	assert.DirExists(t, filepath.Join(states, "folder.json"))
	assert.InDelta(t, 2, m.lastLine()["forgot"], 0)
}

func TestSessionStartForgetsAHundredStatesAtMost(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	states := m.weekLater()
	for i := range 150 {
		writeFile(t, filepath.Join(states, fmt.Sprintf("%08d-0000-4000-8000-000000000000.json", i)))
	}

	m.start()

	left, err := filepath.Glob(filepath.Join(states, "*-0000-4000-8000-000000000000.json"))
	require.NoError(t, err)
	assert.Len(t, left, 50)
}

func TestSessionStartForgetsNoStateOfAnotherUser(t *testing.T) {
	m := newMachine(t)
	states := m.weekLater()
	old := filepath.Join(states, otherSession+".json")
	writeFile(t, old)
	hook.SetUserID(t, os.Getuid()+1)

	m.start()

	assert.FileExists(t, old)
}

func TestSessionStartGoesOnWhenTheStatesCannotBeForgotten(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	states := m.weekLater()
	writeFile(t, filepath.Join(states, otherSession+".json"))
	require.NoError(t, os.Chmod(states, 0o500))
	t.Cleanup(func() { _ = os.Chmod(states, 0o700) })
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText})

	assert.Equal(t, recapText, m.start())
	var messages []any
	for _, line := range m.logLines() {
		messages = append(messages, line["message"])
	}
	assert.Contains(t, messages, "forget the old states")
}
