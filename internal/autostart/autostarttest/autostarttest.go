// Package autostarttest is the contract every Autostart passes.
package autostarttest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
)

// Server returns a server the session can run: an executable in a temporary folder of t, and a
// home folder there that does not exist yet.
func Server(t *testing.T) autostart.Server {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "bin", "remember")
	require.NoError(t, os.MkdirAll(filepath.Dir(program), 0o700))
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n"), 0o700)) //nolint:gosec // an executable
	return autostart.Server{Program: program, Home: filepath.Join(dir, "home")}
}

// Run runs the contract against the subjects open returns, each one new, whatever it drives
// reached through fakes.
func Run(t *testing.T, open func(t *testing.T) autostart.Autostart) {
	t.Helper()

	t.Run("holds nothing before it is installed", func(t *testing.T) {
		state, err := open(t).State(t.Context())

		require.NoError(t, err)
		assert.Equal(t, autostart.State{}, state)
	})

	t.Run("installs and starts the server", func(t *testing.T) {
		a := open(t)
		server := Server(t)
		server.Network, server.Address, server.PublicURL = "mtls", ":7444", "https://memory.example.com"
		server.Path = "/opt/homebrew/bin:/usr/bin:/bin"

		require.NoError(t, a.Install(t.Context(), server))

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.True(t, state.Installed)
		assert.Equal(t, server, state.Server)
		assert.Equal(t, server.Path, state.Path)
		assert.True(t, state.Loaded, "the server starts at once")
	})

	t.Run("says the PATH a server installed without one starts with", func(t *testing.T) {
		a := open(t)
		server := Server(t)
		server.Path = ""

		require.NoError(t, a.Install(t.Context(), server))

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.NotEmpty(t, state.Path)
	})

	t.Run("creates the folder of the log", func(t *testing.T) {
		server := Server(t)

		require.NoError(t, open(t).Install(t.Context(), server))

		info, err := os.Stat(filepath.Dir(server.Log()))
		require.NoError(t, err)
		assert.True(t, info.IsDir())
	})

	t.Run("installs the server again over itself", func(t *testing.T) {
		a := open(t)
		server := Server(t)
		server.Path = "/usr/local/bin:/usr/bin:/bin"
		require.NoError(t, a.Install(t.Context(), server))
		moved := server
		moved.Network, moved.PublicURL = "cloudflare", "https://memory.example.org"
		moved.Path = "/opt/homebrew/bin:/usr/bin:/bin"

		require.NoError(t, a.Install(t.Context(), moved))

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.True(t, state.Installed)
		assert.Equal(t, moved, state.Server)
		assert.True(t, state.Loaded)
	})

	t.Run("uninstalls and stops the server", func(t *testing.T) {
		a := open(t)
		require.NoError(t, a.Install(t.Context(), Server(t)))

		require.NoError(t, a.Uninstall(t.Context()))

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.Equal(t, autostart.State{}, state)
	})

	t.Run("uninstalls nothing without failing", func(t *testing.T) {
		require.NoError(t, open(t).Uninstall(t.Context()))
	})

	t.Run("refuses a server the session could not run", func(t *testing.T) {
		a := open(t)
		server := Server(t)
		for _, refused := range []autostart.Server{
			{Program: "remember", Home: server.Home},
			{Program: server.Program, Home: ".remember"},
			{Program: filepath.Join(server.Home, "missing"), Home: server.Home},
		} {
			require.ErrorIs(t, a.Install(t.Context(), refused), autostart.ErrInvalid, refused)
		}

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.Equal(t, autostart.State{}, state, "nothing refused is installed")
	})

	t.Run("keeps the server installed when it refuses another", func(t *testing.T) {
		a := open(t)
		server := Server(t)
		require.NoError(t, a.Install(t.Context(), server))

		require.ErrorIs(t, a.Install(t.Context(), autostart.Server{Program: "remember", Home: server.Home}),
			autostart.ErrInvalid)

		state, err := a.State(t.Context())
		require.NoError(t, err)
		assert.Equal(t, server, state.Server)
		assert.True(t, state.Loaded)
	})

	t.Run("names what it writes", func(t *testing.T) {
		assert.NotEmpty(t, open(t).Where())
	})
}
