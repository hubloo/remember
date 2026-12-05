package app_test

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/app"
)

func TestCommandsAreTheCommandsOfTheServer(t *testing.T) {
	var names []string
	for _, cmd := range app.Commands() {
		names = append(names, cmd.Name())
	}

	assert.Equal(t, []string{"serve", "install", "uninstall", "provider", "pair", "users", "restore"}, names)
}

func TestOpenAutostartOpensTheOneOfTheSystem(t *testing.T) {
	a, err := app.OpenAutostart()

	require.NoError(t, err)
	if runtime.GOOS == "darwin" {
		assert.Contains(t, a.Where(), "LaunchAgents")
	} else {
		assert.Empty(t, a.Where())
	}
}
