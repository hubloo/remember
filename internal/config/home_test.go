package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
)

// shortDir is a temporary folder short enough for the socket of a home inside it, which the
// temporary folders of macOS are not, removed when the test ends.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "remember-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestLoadHomeTakesTheHomeOfTheEnvironment(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "/tmp/remember-elsewhere/")

	home, err := config.LoadHome()

	require.NoError(t, err)
	assert.Equal(t, config.Home{Dir: "/tmp/remember-elsewhere"}, home)
}

func TestLoadHomeDefaultsToTheRememberFolderOfTheUser(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "")
	t.Setenv("HOME", "/Users/you")

	home, err := config.LoadHome()

	require.NoError(t, err)
	assert.Equal(t, config.Home{Dir: "/Users/you/.remember"}, home)
}

func TestLoadHomeFailsWithoutAUserHome(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "")
	t.Setenv("HOME", "")

	_, err := config.LoadHome()

	require.ErrorContains(t, err, "find the home folder")
}

// longHome is the folder of a home whose socket is one byte longer than a Unix socket takes.
var longHome = "/" + strings.Repeat("r", config.MaxSocketPath-len("/server/remember.sock"))

func TestLoadHomeRefusesAHomeThatIsNotAnAbsolutePath(t *testing.T) {
	for _, dir := range []string{"relative", "~/.remember"} {
		t.Setenv("REMEMBER_HOME", dir)

		_, err := config.LoadHome()

		require.ErrorIs(t, err, config.ErrInvalidHome, dir)
	}
}

func TestLoadHomeTakesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	t.Setenv("REMEMBER_HOME", longHome)

	home, err := config.LoadHome()

	require.NoError(t, err, "a client paired over the network never opens the socket")
	assert.Equal(t, config.Home{Dir: longHome}, home)
}

func TestCheckSocketRefusesASocketLongerThanAUnixSocketTakes(t *testing.T) {
	home := config.Home{Dir: longHome}

	err := home.CheckSocket()

	require.ErrorIs(t, err, config.ErrInvalidHome)
	assert.Contains(t, err.Error(), home.Socket())
	assert.Contains(t, err.Error(), "choose a shorter REMEMBER_HOME")
	assert.Contains(t, err.Error(), "for a client, join a server over the network with `remember join <code>`")
}

func TestCheckSocketTakesTheLongestSocketThatFits(t *testing.T) {
	home := config.Home{Dir: longHome[:len(longHome)-1]}

	require.NoError(t, home.CheckSocket())
	assert.Len(t, home.Socket(), config.MaxSocketPath)
}

func TestHomeNamesThePathsOfTheConventions(t *testing.T) {
	home := config.Home{Dir: "/r"}

	assert.Equal(t, map[string]string{
		"config.yaml":          home.ConfigFile(),
		"server":               home.ServerDir(),
		"server/remember.db":   home.Database(),
		"server/remember.sock": home.Socket(),
		"server/key":           home.ServerKey(),
		"server/secrets":       home.Secrets(),
		"server/tls":           home.TLS(),
		"server/downloads":     home.Downloads(),
		"server/remember.log":  home.ServerLog(),
		"server/remember.lock": home.ServerLock(),
		"client":               home.ClientDir(),
		"client/recaps":        home.Recaps(),
		"client/queue":         home.Queue(),
		"client/hooks.log":     home.HooksLog(),
		"client/agents":        home.Agents(),
	}, map[string]string{
		"config.yaml":          "/r/config.yaml",
		"server":               "/r/server",
		"server/remember.db":   "/r/server/remember.db",
		"server/remember.sock": "/r/server/remember.sock",
		"server/key":           "/r/server/key",
		"server/secrets":       "/r/server/secrets",
		"server/tls":           "/r/server/tls",
		"server/downloads":     "/r/server/downloads",
		"server/remember.log":  "/r/server/remember.log",
		"server/remember.lock": "/r/server/remember.lock",
		"client":               "/r/client",
		"client/recaps":        "/r/client/recaps",
		"client/queue":         "/r/client/queue",
		"client/hooks.log":     "/r/client/hooks.log",
		"client/agents":        "/r/client/agents",
	})
}

func TestEnsureCreatesTheHomeForItsOwnerAlone(t *testing.T) {
	home := config.Home{Dir: filepath.Join(shortDir(t), "a", "home")}

	require.NoError(t, home.Ensure())

	info, err := os.Stat(home.Dir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestEnsureNarrowsAHomeOthersCouldRead(t *testing.T) {
	home := config.Home{Dir: shortDir(t)}
	require.NoError(t, os.Chmod(home.Dir, 0o755))

	require.NoError(t, home.Ensure())

	info, err := os.Stat(home.Dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestEnsureKeepsAHomeAlreadyForItsOwner(t *testing.T) {
	home := config.Home{Dir: shortDir(t)}
	require.NoError(t, os.Chmod(home.Dir, 0o700))
	require.NoError(t, os.WriteFile(home.ConfigFile(), nil, 0o600))

	require.NoError(t, home.Ensure())

	assert.FileExists(t, home.ConfigFile())
}

func TestEnsureFailsWhereNoFolderCanBe(t *testing.T) {
	file := filepath.Join(shortDir(t), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	require.ErrorContains(t, config.Home{Dir: file}.Ensure(), "create the home folder")
	require.ErrorContains(t, config.Home{Dir: filepath.Join(file, "home")}.Ensure(), "create the home folder")
}

func TestEnsureRefusesAnInvalidHome(t *testing.T) {
	require.ErrorIs(t, config.Home{Dir: "relative"}.Ensure(), config.ErrInvalidHome)
}
