package doctor_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
	automocks "github.com/hubloo/remember/internal/autostart/mocks"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
)

// defaults is the configuration of a server without a file.
var defaults = config.Server{
	Providers: config.Providers{"claude": {Type: "claude-code"}, "local": {Type: "onnx"}},
	Models: config.Models{
		Fast:   config.Role{Provider: "claude", Model: "haiku"},
		Strong: config.Role{Provider: "claude", Model: "sonnet"},
	},
	Embedding: config.Embedding{Provider: "local", Model: "bge-m3"},
	Network:   config.Network{Mode: config.NetworkOff, Address: ":7444"},
}

// startsWith is an autostart that starts the server of home with network, address and publicURL.
func startsWith(t *testing.T, home config.Home, network, address, publicURL string) *automocks.Autostart {
	t.Helper()
	return installedAs(t, autostart.State{
		Installed: true,
		Server: autostart.Server{
			Program: "/Users/you/go/bin/remember", Home: home.Dir,
			Network: network, Address: address, PublicURL: publicURL,
		},
		Loaded: true,
	})
}

func TestConfigCheckSaysTheDefaultsWithoutAFile(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	check := doctor.NewConfigCheck(home, notInstalled(t), defaults, nil)

	result := check.Run(t.Context())

	assert.Equal(t, "config", check.Name())
	assert.Equal(t, doctor.OK("no "+home.ConfigFile()+", the defaults: network off, "+
		"models fast haiku through claude and strong sonnet through claude"), result)
}

func TestConfigCheckSaysWhatTheFileSets(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte("network: { mode: mtls }\n"), 0o600))
	server := defaults
	server.Network = config.Network{Mode: config.NetworkMTLS, PublicURL: "https://memory.example.com:7444"}

	result := doctor.NewConfigCheck(home, notInstalled(t), server, nil).Run(t.Context())

	assert.Equal(t, doctor.OK(home.ConfigFile()+": network mtls at https://memory.example.com:7444, "+
		"models fast haiku through claude and strong sonnet through claude"), result)
}

func TestConfigCheckFailsAFileTheServerRefuses(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewConfigCheck(home, notInstalled(t), config.Server{}, config.ErrNoPublicURL).Run(t.Context())

	assert.Equal(t, doctor.Fail("NO_PUBLIC_URL", "correct "+home.ConfigFile()+" where it says, or move it away for the defaults"), result)
}

func TestConfigCheckSaysTheNetworkTheServerStartsWith(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := startsWith(t, home, "mtls", "", "https://memory.example.com:7444")

	result := doctor.NewConfigCheck(home, a, defaults, nil).Run(t.Context())

	assert.Equal(t, doctor.OK("no "+home.ConfigFile()+", the defaults: network mtls at https://memory.example.com:7444 (from remember install), "+
		"models fast haiku through claude and strong sonnet through claude"), result)
}

func TestConfigCheckSaysTheFileWhenTheServerStartsWithoutANetwork(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewConfigCheck(home, startsWith(t, home, "", "", ""), defaults, nil).Run(t.Context())

	assert.Equal(t, doctor.OK("no "+home.ConfigFile()+", the defaults: network off, "+
		"models fast haiku through claude and strong sonnet through claude"), result)
}

func TestConfigCheckFailsANetworkTheServerStartsWithAndRefuses(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewConfigCheck(home, startsWith(t, home, "cloudflare", "", ""), defaults, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "the network the server starts with is refused: NO_PUBLIC_URL")
	assert.Equal(t, "run `remember install` again with a network the server can serve: --network and --public-url", result.Fix)
}

func TestConfigCheckSaysTheFileWhenItCannotReadHowTheServerStarts(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, autostart.ErrMalformed)

	result := doctor.NewConfigCheck(home, a, defaults, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusOK, result.Status)
	assert.Contains(t, result.Finding, "network off")
}
