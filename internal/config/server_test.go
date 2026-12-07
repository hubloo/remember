package config_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
)

// serverHome gives the test an environment of its own, whatever the one it runs in, and a home
// holding content as its config.yaml, none when content is empty.
func serverHome(t *testing.T, content string) config.Home {
	t.Helper()
	for _, name := range []string{"REMEMBER_LOG_LEVEL", "REMEMBER_LOG_PRETTY", "REMEMBER_NETWORK", "REMEMBER_ADDRESS", "REMEMBER_PUBLIC_URL"} {
		t.Setenv(name, "")
	}
	home := config.Home{Dir: shortDir(t)}
	t.Setenv("REMEMBER_HOME", home.Dir)
	if content != "" {
		require.NoError(t, os.WriteFile(home.ConfigFile(), []byte(content), 0o600))
	}
	return home
}

// claudeCode is what the implementation of the type claude-code reads of the settings of a
// provider.
type claudeCode struct {
	BaseURL string `yaml:"base_url"`
}

func baseURL(t *testing.T, p config.Provider) string {
	t.Helper()
	var settings claudeCode
	require.NoError(t, p.Settings.Decode(&settings))
	return settings.BaseURL
}

func types(providers config.Providers) map[string]string {
	got := map[string]string{}
	for name, p := range providers {
		got[name] = p.Type
	}
	return got
}

func TestLoadServerRunsTheDefaultsWithoutAFile(t *testing.T) {
	home := serverHome(t, "")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, home, cfg.Home)
	assert.Equal(t, config.Log{Level: "info"}, cfg.Log)
	assert.Equal(t, map[string]string{"claude": "claude-code", "local": "onnx"}, types(cfg.Providers))
	assert.Empty(t, baseURL(t, cfg.Providers["claude"]))
	require.NoError(t, cfg.Providers["local"].Settings.Decode(&struct{}{}))
	assert.Equal(t, config.Models{
		Fast:   config.Role{Provider: "claude", Model: "haiku"},
		Strong: config.Role{Provider: "claude", Model: "sonnet"},
	}, cfg.Models)
	assert.Equal(t, config.Embedding{Provider: "local", Model: "bge-m3"}, cfg.Embedding)
	assert.Equal(t, config.Network{Mode: config.NetworkOff, Address: ":7444"}, cfg.Network)
}

func TestLoadServerRunsTheDefaultsOfAFileWithNothingInIt(t *testing.T) {
	serverHome(t, "")
	want, err := config.LoadServer()
	require.NoError(t, err)

	for _, content := range []string{"\n", "# later\n", "{}\n"} {
		serverHome(t, content)

		cfg, err := config.LoadServer()

		require.NoError(t, err, content)
		assert.Equal(t, want.Models, cfg.Models, content)
		assert.Equal(t, want.Embedding, cfg.Embedding, content)
		assert.Equal(t, want.Network, cfg.Network, content)
		assert.Equal(t, types(want.Providers), types(cfg.Providers), content)
	}
}

func TestTheDefaultsAreTheFileOfTheConventions(t *testing.T) {
	doc, err := os.ReadFile("../../docs/conventions/config.md")
	require.NoError(t, err)
	_, block, found := strings.Cut(string(doc), "```yaml\n")
	require.True(t, found, "config.md writes the defaults in a yaml block")
	block, _, found = strings.Cut(block, "```")
	require.True(t, found)
	serverHome(t, "")
	want, err := config.LoadServer()
	require.NoError(t, err)
	serverHome(t, block)

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, want.Models, cfg.Models)
	assert.Equal(t, want.Embedding, cfg.Embedding)
	assert.Equal(t, want.Network, cfg.Network)
	assert.Equal(t, types(want.Providers), types(cfg.Providers))
	assert.Equal(t, baseURL(t, want.Providers["claude"]), baseURL(t, cfg.Providers["claude"]))
	require.NoError(t, cfg.Providers["local"].Settings.Decode(&struct{}{}))
}

func TestLoadServerReadsTheFile(t *testing.T) {
	serverHome(t, `
providers:
  gateway:
    type: claude-code
    base_url: https://llm.example.com
  vectors: { type: onnx }
models:
  fast: { provider: gateway, model: claude-haiku-4-5 }
  strong: { provider: gateway, model: claude-sonnet-4-5 }
embedding:
  provider: vectors
  model: bge-m3
network:
  mode: mtls
  address: 0.0.0.0:7500
  public_url: https://memory.example.com:7500
`)

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"claude": "claude-code", "local": "onnx", "gateway": "claude-code", "vectors": "onnx"}, types(cfg.Providers))
	assert.Equal(t, "https://llm.example.com", baseURL(t, cfg.Providers["gateway"]))
	assert.Equal(t, config.Models{
		Fast:   config.Role{Provider: "gateway", Model: "claude-haiku-4-5"},
		Strong: config.Role{Provider: "gateway", Model: "claude-sonnet-4-5"},
	}, cfg.Models)
	assert.Equal(t, config.Embedding{Provider: "vectors", Model: "bge-m3"}, cfg.Embedding)
	assert.Equal(t, config.Network{Mode: config.NetworkMTLS, Address: "0.0.0.0:7500", PublicURL: "https://memory.example.com:7500"}, cfg.Network)
}

func TestLoadServerKeepsTheDefaultsTheFileLeavesOut(t *testing.T) {
	serverHome(t, "models:\n  strong: { model: claude-sonnet-4-5 }\nembedding:\n  provider: ''\nnetwork:\n  mode: cloudflare\n  public_url: https://memory.example.com\n")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"claude": "claude-code", "local": "onnx"}, types(cfg.Providers))
	assert.Equal(t, config.Models{
		Fast:   config.Role{Provider: "claude", Model: "haiku"},
		Strong: config.Role{Provider: "claude", Model: "claude-sonnet-4-5"},
	}, cfg.Models)
	assert.Equal(t, config.Embedding{Provider: "local", Model: "bge-m3"}, cfg.Embedding)
	assert.Equal(t, config.Network{Mode: config.NetworkCloudflare, Address: "127.0.0.1:7444", PublicURL: "https://memory.example.com"}, cfg.Network)
}

func TestAProviderOfTheFileReplacesTheDefaultOfItsName(t *testing.T) {
	serverHome(t, "providers:\n  claude:\n    type: claude-code\n    base_url: https://llm.example.com\n  local:\n    type: other-embedder\n")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"claude": "claude-code", "local": "other-embedder"}, types(cfg.Providers))
	assert.Equal(t, "https://llm.example.com", baseURL(t, cfg.Providers["claude"]))
}

func TestLoadServerKeepsTheSettingsOfAProviderForItsImplementation(t *testing.T) {
	serverHome(t, "providers:\n  claude:\n    type: claude-code\n    base_url: https://llm.example.com\n    timeout: 30s\n")

	cfg, err := config.LoadServer()
	require.NoError(t, err)

	err = cfg.Providers["claude"].Settings.Decode(&claudeCode{})

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), `[5:5] unknown field "timeout"`)
}

func TestLoadServerTakesTheEnvironmentOverTheFile(t *testing.T) {
	serverHome(t, "network:\n  mode: cloudflare\n  address: 127.0.0.1:7500\n  public_url: https://memory.example.com\n")
	t.Setenv("REMEMBER_NETWORK", "mtls")
	t.Setenv("REMEMBER_ADDRESS", ":7600")
	t.Setenv("REMEMBER_PUBLIC_URL", "https://memory.example.org:7600")
	t.Setenv("REMEMBER_LOG_LEVEL", "debug")
	t.Setenv("REMEMBER_LOG_PRETTY", "true")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, config.Network{Mode: config.NetworkMTLS, Address: ":7600", PublicURL: "https://memory.example.org:7600"}, cfg.Network)
	assert.Equal(t, config.Log{Level: "debug", Pretty: true}, cfg.Log)
}

func TestLoadServerTakesTheEnvironmentOverTheDefaults(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_NETWORK", "cloudflare")
	t.Setenv("REMEMBER_PUBLIC_URL", "https://memory.example.com")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, config.Network{Mode: config.NetworkCloudflare, Address: "127.0.0.1:7444", PublicURL: "https://memory.example.com"}, cfg.Network)
}

func TestLoadServerServesCloudflareOnTheLoopbackAlone(t *testing.T) {
	for address, want := range map[string]string{
		":7500":           "127.0.0.1:7500",
		"127.0.0.2:7500":  "127.0.0.2:7500",
		"[::1]:7500":      "[::1]:7500",
		"localhost:7500":  "localhost:7500",
		"127.0.0.1:65535": "127.0.0.1:65535",
	} {
		serverHome(t, "network:\n  mode: cloudflare\n  public_url: https://memory.example.com\n")
		t.Setenv("REMEMBER_ADDRESS", address)

		cfg, err := config.LoadServer()

		require.NoError(t, err, address)
		assert.Equal(t, want, cfg.Network.Address, address)
	}
	for _, address := range []string{"0.0.0.0:7444", "[::]:7444", "192.168.1.2:7444", "memory.example.com:7444"} {
		serverHome(t, "network:\n  mode: cloudflare\n  public_url: https://memory.example.com\n")
		t.Setenv("REMEMBER_ADDRESS", address)

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrInvalidNetwork, address)
	}
}

func TestLoadServerKeepsAnAddressWithoutAHostOutsideCloudflare(t *testing.T) {
	serverHome(t, "network:\n  mode: mtls\n  public_url: https://memory.example.com\n")

	cfg, err := config.LoadServer()

	require.NoError(t, err)
	assert.Equal(t, ":7444", cfg.Network.Address)
}

func TestLoadServerRefusesAnUnknownKeyWithItsLine(t *testing.T) {
	home := serverHome(t, "network:\n  mode: off\n  port: 7444\n")

	_, err := config.LoadServer()

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, `INVALID_CONFIG_FILE: `+home.ConfigFile()+`: [3:3] unknown field "port"`, err.Error())
}

func TestLoadServerRefusesAProviderWithoutATypeWithItsLine(t *testing.T) {
	for content, where := range map[string]string{
		"providers:\n  local:\n": "[2:3]",
		"providers:\n  claude: { type: claude-code }\n  gateway: { base_url: https://llm.example.com }\n": "[3:3]",
	} {
		home := serverHome(t, content)

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrInvalidProvider, content)
		assert.Contains(t, err.Error(), home.ConfigFile()+": "+where+" the provider ", content)
	}
}

func TestLoadServerTakesAProviderNameThatCanNameAFile(t *testing.T) {
	for _, name := range []string{"a", "0x", "my-gateway_2", strings.Repeat("a", 64)} {
		serverHome(t, "providers:\n  '"+name+"': { type: claude-code }\n")

		cfg, err := config.LoadServer()

		require.NoError(t, err, name)
		assert.Equal(t, "claude-code", cfg.Providers[name].Type, name)
	}
}

func TestLoadServerRefusesAProviderNameThatCannotNameAFileWithItsLine(t *testing.T) {
	for _, name := range []string{"Claude", "-x", "_x", "a.b", "a/b", "", "é", strings.Repeat("a", 65), "sk-ant-api03-Do-Not-Print"} {
		home := serverHome(t, "providers:\n  claude: { type: claude-code }\n  '"+name+"': { type: claude-code }\n")

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrInvalidProvider, name)
		assert.Contains(t, err.Error(), home.ConfigFile()+": [3:3] a provider is named with", name)
		if name != "" {
			assert.NotContains(t, err.Error(), name, name)
		}
	}
}

func TestValidateRefusesAProviderNameThatCannotNameAFile(t *testing.T) {
	cfg := config.Server{Providers: config.Providers{"Gateway": {Type: "claude-code"}}}

	err := cfg.Validate()

	require.ErrorIs(t, err, config.ErrInvalidProvider)
	assert.NotContains(t, err.Error(), "Gateway")
}

func TestValidateRefusesAProviderWithoutAType(t *testing.T) {
	cfg := config.Server{Providers: config.Providers{"gateway": {}}}

	require.ErrorIs(t, cfg.Validate(), config.ErrInvalidProvider)
}

func TestLoadServerRefusesARoleNamingAnUnknownProvider(t *testing.T) {
	for _, content := range []string{
		"models:\n  fast: { provider: gateway }\n",
		"models:\n  strong: { provider: gateway }\n",
		"embedding: { provider: gateway }\n",
	} {
		serverHome(t, content)

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrUnknownProvider, content)
		assert.Contains(t, err.Error(), `names "gateway", which is not one of the providers: claude, local`, content)
	}
}

func TestLoadServerNeverQuotesARoleNamingWhatNoProviderMayBeNamed(t *testing.T) {
	serverHome(t, "models:\n  fast: { provider: sk-ant-api03-Do-Not-Print }\n")

	_, err := config.LoadServer()

	require.ErrorIs(t, err, config.ErrUnknownProvider)
	assert.NotContains(t, err.Error(), "Do-Not-Print")
}

func TestLoadServerRefusesAnUnknownNetworkMode(t *testing.T) {
	serverHome(t, "network:\n  mode: tls\n")

	_, err := config.LoadServer()

	require.ErrorIs(t, err, config.ErrInvalidNetwork)

	serverHome(t, "")
	t.Setenv("REMEMBER_NETWORK", "on")

	_, err = config.LoadServer()

	require.ErrorIs(t, err, config.ErrInvalidNetwork)
}

func TestLoadServerRefusesAnAddressWithoutAPort(t *testing.T) {
	for _, address := range []string{"7444", "localhost", ":http", ":70000", ":+80", ":080", "a:b:7444"} {
		serverHome(t, "")
		t.Setenv("REMEMBER_ADDRESS", address)

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrInvalidNetwork, address)
	}
	for _, address := range []string{"127.0.0.1:0", "[::1]:7444", "0.0.0.0:7444", "localhost:65535"} {
		serverHome(t, "")
		t.Setenv("REMEMBER_ADDRESS", address)

		_, err := config.LoadServer()

		require.NoError(t, err, address)
	}
}

func TestLoadServerRefusesANetworkWithoutAPublicURL(t *testing.T) {
	for _, mode := range []string{"mtls", "cloudflare"} {
		serverHome(t, "network:\n  mode: "+mode+"\n")

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrNoPublicURL, mode)
	}
}

func TestLoadServerRefusesAPublicURLThatIsNotHTTPS(t *testing.T) {
	for _, publicURL := range []string{"http://memory.example.com", "memory.example.com", "https://", "https://name:secret@memory.example.com", "https://%zz"} {
		serverHome(t, "")
		t.Setenv("REMEMBER_NETWORK", "mtls")
		t.Setenv("REMEMBER_PUBLIC_URL", publicURL)

		_, err := config.LoadServer()

		require.ErrorIs(t, err, config.ErrInvalidNetwork, publicURL)
		assert.NotContains(t, err.Error(), "secret", publicURL)
	}
}

func TestLoadServerRefusesAnInvalidHome(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", "relative")

	_, err := config.LoadServer()

	require.ErrorIs(t, err, config.ErrInvalidHome)
}

func TestLoadServerRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", longHome)

	_, err := config.LoadServer()

	require.ErrorIs(t, err, config.ErrInvalidHome, "the server listens on its socket")
}

func TestLoadServerRefusesAMalformedValue(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_LOG_PRETTY", "maybe")

	_, err := config.LoadServer()

	require.ErrorContains(t, err, "load the configuration")
}

func TestLoadServerFailsOnAFileItCannotRead(t *testing.T) {
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", "/dev/null/remember")

	_, err := config.LoadServer()

	require.ErrorContains(t, err, "read the configuration file")
}

func TestLoadServerCreatesNothing(t *testing.T) {
	home := config.Home{Dir: shortDir(t) + "/home"}
	serverHome(t, "")
	t.Setenv("REMEMBER_HOME", home.Dir)

	_, err := config.LoadServer()

	require.NoError(t, err)
	assert.NoDirExists(t, home.Dir)
}

func TestProvidersNamesAreSorted(t *testing.T) {
	providers := config.Providers{"local": {}, "gateway": {}, "claude": {}}

	assert.Equal(t, []string{"claude", "gateway", "local"}, providers.Names())
}
