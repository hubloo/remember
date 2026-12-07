package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
)

func TestLoadInstallLetsTheFlagsWinOverTheEnvironmentAndTheFile(t *testing.T) {
	serverHome(t, "network: { mode: mtls, address: ':7000', public_url: https://file.example.com }\n")
	t.Setenv("REMEMBER_ADDRESS", ":7100")
	t.Setenv("REMEMBER_PUBLIC_URL", "https://environment.example.com")
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/bin:/bin")

	cfg, install, err := config.LoadInstall(config.Network{PublicURL: "https://flag.example.com"}, config.Network{})

	require.NoError(t, err)
	assert.Equal(t, config.Network{Mode: config.NetworkMTLS, Address: ":7100", PublicURL: "https://flag.example.com"}, cfg.Network)
	assert.Equal(t, config.Install{
		Network: config.Network{Address: ":7100", PublicURL: "https://flag.example.com"},
		Path:    "/opt/homebrew/bin:/usr/bin:/bin",
	}, install, "the mode is the file's alone, for the file to decide")
}

func TestLoadInstallKeepsTheNetworkOfTheServerInstalled(t *testing.T) {
	serverHome(t, "network: { mode: off }\n")
	t.Setenv("REMEMBER_ADDRESS", ":7100")
	installed := config.Network{Mode: config.NetworkMTLS, Address: ":7000", PublicURL: "https://installed.example.com"}

	cfg, install, err := config.LoadInstall(config.Network{PublicURL: "https://flag.example.com"}, installed)

	require.NoError(t, err)
	want := config.Network{Mode: config.NetworkMTLS, Address: ":7100", PublicURL: "https://flag.example.com"}
	assert.Equal(t, want, cfg.Network, "the flags, then the environment, then the server installed, then the file")
	assert.Equal(t, want, install.Network)
}

func TestLoadInstallLeavesToTheFileWhatNothingGives(t *testing.T) {
	home := serverHome(t, "")

	cfg, install, err := config.LoadInstall(config.Network{}, config.Network{})

	require.NoError(t, err)
	assert.Equal(t, home, cfg.Home)
	assert.Equal(t, config.Network{Mode: config.NetworkOff, Address: ":7444"}, cfg.Network)
	assert.Equal(t, config.Network{}, install.Network)
}

func TestLoadInstallRefusesANetworkTheServerCannotServe(t *testing.T) {
	serverHome(t, "")

	_, _, err := config.LoadInstall(config.Network{Mode: config.NetworkMTLS}, config.Network{})

	require.ErrorIs(t, err, config.ErrNoPublicURL)
}

func TestLoadInstallRefusesAnInvalidHome(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", "relative")

	_, _, err := config.LoadInstall(config.Network{}, config.Network{})

	require.ErrorIs(t, err, config.ErrInvalidHome)
}

func TestLoadInstallRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", longHome)

	_, _, err := config.LoadInstall(config.Network{}, config.Network{})

	require.ErrorIs(t, err, config.ErrInvalidHome)
}
