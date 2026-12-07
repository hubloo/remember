package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
)

func TestLoadClientReadsTheEnvironment(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "/tmp/remember-client")
	t.Setenv("REMEMBER_LOG_LEVEL", "debug")
	t.Setenv("REMEMBER_LOG_PRETTY", "true")

	cfg, err := config.LoadClient()

	require.NoError(t, err)
	assert.Equal(t, config.Client{
		Home: config.Home{Dir: "/tmp/remember-client"},
		Log:  config.Log{Level: "debug", Pretty: true},
	}, cfg)
}

func TestLoadClientLogsInformationByDefault(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "")
	t.Setenv("HOME", "/Users/you")
	t.Setenv("REMEMBER_LOG_LEVEL", "")
	t.Setenv("REMEMBER_LOG_PRETTY", "")

	cfg, err := config.LoadClient()

	require.NoError(t, err)
	assert.Equal(t, config.Client{
		Home: config.Home{Dir: "/Users/you/.remember"},
		Log:  config.Log{Level: "info"},
	}, cfg)
}

func TestLoadClientRefusesAMalformedValue(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "/tmp/remember-client")
	t.Setenv("REMEMBER_LOG_PRETTY", "maybe")

	_, err := config.LoadClient()

	require.ErrorContains(t, err, "load the configuration")
}

func TestLoadClientTakesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	t.Setenv("REMEMBER_HOME", longHome)

	cfg, err := config.LoadClient()

	require.NoError(t, err, "a client paired over the network never opens the socket")
	assert.Equal(t, longHome, cfg.Home.Dir)
}

func TestInternalSwitchesRememberOffForATrueValueAlone(t *testing.T) {
	for value, internal := range map[string]bool{"1": true, "true": true, "": false, "0": false, "false": false, "maybe": false} {
		t.Setenv("REMEMBER_INTERNAL", value)

		assert.Equal(t, internal, config.Internal(), value)
	}
}

func TestLoadClientRefusesAnInvalidHome(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "relative")

	_, err := config.LoadClient()

	require.ErrorIs(t, err, config.ErrInvalidHome)
}
