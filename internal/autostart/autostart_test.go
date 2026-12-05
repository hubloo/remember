package autostart_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
)

// executable writes an executable file named remember into dir and returns its path.
func executable(t *testing.T, dir string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	program := filepath.Join(dir, "remember")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\n"), 0o700)) //nolint:gosec // an executable
	return program
}

func TestCheckAcceptsAServerTheSessionCanRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, program := range []string{
		executable(t, dir),
		executable(t, filepath.Join(dir, "go-build", "bin")),
		executable(t, filepath.Join(dir, "3f", "4a"+strings.Repeat("0a", 31)+"-d")),
	} {
		server := autostart.Server{
			Program: program, Home: "/Users/you/.remember", PublicURL: "https://mémoire.example.com/\"'",
		}

		require.NoError(t, server.Check(), program)
	}
}

func TestCheckRefusesAServerTheSessionCouldNotRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	program := executable(t, dir)
	plain := filepath.Join(dir, "plain")
	require.NoError(t, os.WriteFile(plain, nil, 0o600))
	for name, server := range map[string]autostart.Server{
		"a relative program":        {Program: "remember", Home: "/Users/you/.remember"},
		"a relative home":           {Program: program, Home: ".remember"},
		"a program that is missing": {Program: filepath.Join(dir, "missing"), Home: "/Users/you/.remember"},
		"a program not executable":  {Program: plain, Home: "/Users/you/.remember"},
		"a folder":                  {Program: dir, Home: "/Users/you/.remember"},
		"a program go run built": {
			Program: executable(t, filepath.Join(dir, "go-build123", "b001", "exe")), Home: "/Users/you/.remember",
		},
		"a program go run keeps in the build cache": {
			Program: executable(t, filepath.Join(dir, "go-build", "3f", "3f"+strings.Repeat("0a", 31)+"-d")),
			Home:    "/Users/you/.remember",
		},
		"a control character in the program": {Program: program + "\n", Home: "/Users/you/.remember"},
		"a control character in the home":    {Program: program, Home: "/Users/you/.remember\x00"},
		"a control character in the network": {Program: program, Home: "/Users/you/.remember", Network: "mtls\r"},
		"a control character in the address": {Program: program, Home: "/Users/you/.remember", Address: ":7444\t"},
		"a control character in the public URL": {
			Program: program, Home: "/Users/you/.remember", PublicURL: "https://memory.example.com/\x7f",
		},
		"a control character in the PATH": {Program: program, Home: "/Users/you/.remember", Path: "/usr/bin\n/bin"},
	} {
		require.ErrorIs(t, server.Check(), autostart.ErrInvalid, name)
	}
}

func TestLogIsTheLogOfTheServerInItsHome(t *testing.T) {
	t.Parallel()
	server := autostart.Server{Home: "/Users/you/.remember"}

	assert.Equal(t, "/Users/you/.remember/server/remember.log", server.Log())
}

func TestEnvironmentHoldsTheHomeAndTheNetworkGiven(t *testing.T) {
	t.Parallel()
	server := autostart.Server{
		Program: "/Users/you/go/bin/remember", Home: "/Users/you/.remember",
		Network: "mtls", Address: ":7444", PublicURL: "https://memory.example.com",
		Path: "/opt/homebrew/bin:/usr/bin:/bin",
	}

	assert.Equal(t, map[string]string{
		"REMEMBER_HOME":       "/Users/you/.remember",
		"REMEMBER_NETWORK":    "mtls",
		"REMEMBER_ADDRESS":    ":7444",
		"REMEMBER_PUBLIC_URL": "https://memory.example.com",
		"PATH":                "/opt/homebrew/bin:/usr/bin:/bin",
	}, server.Environment())
	assert.Equal(t, server, autostart.ServerOf(server.Program, server.Environment()))
}

func TestEnvironmentLeavesOutWhatWasNotGiven(t *testing.T) {
	t.Parallel()
	server := autostart.Server{Program: "/Users/you/go/bin/remember", Home: "/Users/you/.remember"}

	assert.Equal(t, map[string]string{"REMEMBER_HOME": "/Users/you/.remember"}, server.Environment())
	assert.Equal(t, server, autostart.ServerOf(server.Program, server.Environment()))
}

func TestServerOfIgnoresTheOtherVariables(t *testing.T) {
	t.Parallel()

	server := autostart.ServerOf("/opt/remember", map[string]string{"REMEMBER_HOME": "/srv/remember", "LANG": "en_US.UTF-8"})

	assert.Equal(t, autostart.Server{Program: "/opt/remember", Home: "/srv/remember"}, server)
}
