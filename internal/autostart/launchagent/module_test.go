package launchagent_test

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/launchagent"
)

func TestModuleProvidesTheLaunchAgentOfTheAccountOnMacOS(t *testing.T) {
	t.Setenv("HOME", "/Users/you")
	var a autostart.Autostart

	fxtest.New(t, autostart.Module, launchagent.Module, fx.Populate(&a)).RequireStart().RequireStop()

	if runtime.GOOS == "darwin" {
		assert.Equal(t, "/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist", a.Where())
	} else {
		require.ErrorIs(t, a.Install(t.Context(), autostart.Server{}), autostart.ErrUnsupported)
	}
}

func TestOpenIsTheLaunchAgentOfTheAccount(t *testing.T) {
	t.Setenv("HOME", "/Users/you")

	a, err := launchagent.Open()

	require.NoError(t, err)
	assert.Equal(t, "/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist", a.Where())
}

func TestOpenFailsWithoutAHomeFolder(t *testing.T) {
	t.Setenv("HOME", "")

	_, err := launchagent.Open()

	require.ErrorContains(t, err, "find the home folder")
}
