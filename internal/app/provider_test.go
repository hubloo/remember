package app_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/secret/sealed"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// key is the key of a provider in the tests.
const key = "sk-test-0123456789abcdef"

// notTerminal is an input that is no terminal.
func notTerminal(io.Reader) (int, bool) { return 0, false }

// keyOf reads the key kept for provider in home.
func keyOf(t *testing.T, home config.Home, provider string) (string, bool) {
	t.Helper()
	keys, err := sealed.New(sealed.Paths{Key: home.ServerKey(), Secrets: home.Secrets()})
	require.NoError(t, err)
	got, ok, err := keys.Key(t.Context(), provider)
	require.NoError(t, err)
	return got, ok
}

func TestProviderKeyKeepsTheKeyOfItsInputSealed(t *testing.T) {
	home := home(t)

	code, stdout, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key+"\n"), "provider", "key", "claude")

	require.Equal(t, 0, code, stderr)
	got, ok := keyOf(t, home, "claude")
	assert.True(t, ok)
	assert.Equal(t, key, got)
	assert.Contains(t, stdout, "The key of claude is kept")
	assert.NotContains(t, stdout+stderr, key, "a key is never written back")
	data, err := os.ReadFile(filepath.Join(home.Secrets(), "claude"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), key, "a key is kept sealed")
}

func TestProviderKeyReadsOneHiddenLineFromATerminal(t *testing.T) {
	home := home(t)
	read := 0
	sys := app.System{
		Terminal: func(io.Reader) (int, bool) { return 7, true },
		ReadHidden: func(fd int) ([]byte, error) {
			read = fd
			return []byte("  " + key + "  "), nil
		},
	}

	code, _, stderr := run(t.Context(), sys, strings.NewReader(""), "provider", "key", "claude")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, 7, read)
	assert.Contains(t, stderr, "The key of claude (hidden): ")
	got, _ := keyOf(t, home, "claude")
	assert.Equal(t, key, got)
}

func TestProviderKeySaysWhenTheTerminalCannotBeRead(t *testing.T) {
	home(t)
	sys := app.System{
		Terminal:   func(io.Reader) (int, bool) { return 7, true },
		ReadHidden: func(int) ([]byte, error) { return nil, errors.New("not a tty") },
	}

	code, _, stderr := run(t.Context(), sys, strings.NewReader(""), "provider", "key", "claude")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "not a tty")
}

func TestProviderKeyRefusesAnEmptyKey(t *testing.T) {
	home := home(t)

	code, _, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader("\n"), "provider", "key", "claude")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "EMPTY_KEY")
	assert.NoFileExists(t, filepath.Join(home.Secrets(), "claude"))
}

func TestProviderKeyRefusesAKeyHoldingSpaceFromATerminal(t *testing.T) {
	home(t)
	sys := app.System{
		Terminal:   func(io.Reader) (int, bool) { return 7, true },
		ReadHidden: func(int) ([]byte, error) { return []byte("two words"), nil },
	}

	code, _, stderr := run(t.Context(), sys, strings.NewReader(""), "provider", "key", "claude")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_KEY")
	assert.NotContains(t, stderr, "two words")
}

func TestProviderKeyRefusesAProviderTheConfigurationDoesNotDeclare(t *testing.T) {
	home(t)

	code, _, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key), "provider", "key", "anthropic")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "UNKNOWN_PROVIDER")
	assert.Contains(t, stderr, "claude, local")
	assert.NotContains(t, stderr, "anthropic", "a key pasted in place of the name is never printed")
}

func TestProviderKeyRefusesANameNoProviderHas(t *testing.T) {
	home(t)

	code, _, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key), "provider", "key", "../claude")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_PROVIDER")
	assert.NotContains(t, stderr, "../claude", "a name refused is never quoted")
}

func TestProviderKeyRefusesAConfigurationTheServerCannotRun(t *testing.T) {
	home(t)
	t.Setenv("REMEMBER_NETWORK", "loud")

	code, _, _ := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key), "provider", "key", "claude")

	assert.Equal(t, cli.ExitRefused, code)
}

func TestProviderKeySaysWhenTheKeyOfTheServerIsExposed(t *testing.T) {
	home := home(t)
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	require.NoError(t, os.WriteFile(home.ServerKey(), make([]byte, 32), 0o644)) //nolint:gosec // exposed on purpose

	code, _, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key), "provider", "key", "claude")

	assert.Equal(t, cli.ExitMachine, code)
	assert.Contains(t, stderr, "SERVER_KEY_EXPOSED")
}

func TestProviderKeyRemoveForgetsTheKey(t *testing.T) {
	home := home(t)
	code, _, stderr := run(t.Context(), app.System{Terminal: notTerminal}, strings.NewReader(key), "provider", "key", "claude")
	require.Equal(t, 0, code, stderr)

	code, stdout, stderr := run(t.Context(), app.System{}, nil, "provider", "key", "claude", "--remove")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "The key of claude is forgotten.\n", stdout)
	_, ok := keyOf(t, home, "claude")
	assert.False(t, ok)

	code, stdout, _ = run(t.Context(), app.System{}, nil, "provider", "key", "claude", "--remove")

	assert.Equal(t, 0, code)
	assert.Equal(t, "No key of claude was kept.\n", stdout)
}

func TestProviderKeyRemoveRefusesAnInvalidHome(t *testing.T) {
	home(t)
	t.Setenv("REMEMBER_HOME", "relative")

	code, _, stderr := run(t.Context(), app.System{}, nil, "provider", "key", "claude", "--remove")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_HOME")
}

func TestProviderKeyRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	home := longHome(t)

	for _, args := range [][]string{{"provider", "key", "claude"}, {"provider", "key", "claude", "--remove"}} {
		code, _, stderr := run(t.Context(), app.System{}, strings.NewReader(key+"\n"), args...)

		assert.Equal(t, cli.ExitRefused, code, args)
		assert.Contains(t, stderr, "INVALID_HOME", args)
	}
	assert.NoDirExists(t, home.Dir, "the keys of a server are kept where a server runs")
}

func TestProviderKeyRemoveSaysWhenTheKeysCannotBeRead(t *testing.T) {
	home := home(t)
	require.NoError(t, os.MkdirAll(home.Secrets(), 0o700))
	require.NoError(t, os.Chmod(home.Secrets(), 0o000))
	t.Cleanup(func() { _ = os.Chmod(home.Secrets(), 0o700) })

	code, _, _ := run(t.Context(), app.System{}, nil, "provider", "key", "claude", "--remove")

	assert.Equal(t, cli.ExitFailed, code)
}

func TestTerminalTellsAFileThatIsNoTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "input")
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	_, isFile := app.Terminal(f)
	_, isReader := app.Terminal(strings.NewReader(""))

	assert.False(t, isFile)
	assert.False(t, isReader)
}
