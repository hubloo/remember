package credential_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/credential"
)

func TestAgentsAreClaudeCode(t *testing.T) {
	assert.Equal(t, []string{"claude-code"}, credential.Agents())
	require.NoError(t, credential.CheckAgent("claude-code"))
}

func TestCheckAgentRefusesAnotherTypeWithoutQuotingIt(t *testing.T) {
	for _, agent := range []string{"", "codex", "Claude-Code", "sk-example"} {
		err := credential.CheckAgent(agent)

		require.ErrorIs(t, err, credential.ErrUnknownAgent, "%q", agent)
		assert.Contains(t, err.Error(), "claude-code alone")
		if agent != "" {
			assert.NotContains(t, err.Error(), agent)
		}
	}
}

func TestCheckBaseURLTakesTheAddressesOfAnAPIOverHTTPS(t *testing.T) {
	for _, baseURL := range []string{
		"", "https://gateway.example.com", "https://gateway.example.com:8443/v1", "https://GATEWAY.example.com.",
		"https://203.0.113.10", "https://[2001:db8::10]:8443", "https://8.8.8.8", "https://100.63.255.255",
		"https://100.128.0.1", "https://172.32.0.1", "https://1.2.3.4.", "https://localhost.example.com", "https://0x7f.example.com",
		"https://" + strings.Repeat("x", 2000) + ".example", "https://xn--bcher-kva.example",
		"https://192.0.1.1", "https://198.17.255.255", "https://198.20.0.1", "https://223.255.255.255",
		"https://[64:ff9b::808:808]", "https://[64:ff9b::8.8.8.8]", "https://[2002:808:808::1]", "https://[::808:808]",
		"https://[::ffff:0:808:808]", "https://[2001:1::1]", "https://[2600::1]",
	} {
		assert.NoError(t, credential.CheckBaseURL(baseURL), baseURL)
	}
}

func TestCheckBaseURLRefusesWhatIsNoAddressOfAnAPI(t *testing.T) {
	for _, baseURL := range []string{
		"gateway.example.com", "ftp://gateway.example.com", "https://", "http:///v1", "://nowhere",
		"https://gateway.example.com/\x00", "https://" + strings.Repeat("x", credential.MaxBaseURLSize),
		"https://gateway.example.com\\@127.0.0.1", "https://user:secret@gateway.example.com",
		"https://gateway.example.com/a b", "https://gateway.example.com\t", "https:gateway.example.com",
	} {
		err := credential.CheckBaseURL(baseURL)

		require.ErrorIs(t, err, credential.ErrInvalidBaseURL, "%q", baseURL)
		assert.NotContains(t, err.Error(), "gateway")
	}
}

func TestCheckBaseURLRefusesAHostNotInASCIIWhichClaudeWouldMap(t *testing.T) {
	for _, host := range []string{
		"\uff11\uff12\uff17.\uff10.\uff10.\uff11", "127\u30020\u30020\u30021", "127\uff0e0\uff0e0\uff0e1",
		"gateway.ex\u00e4mple.com", "%e4%b8%ad.example", "gateway\u00ad.example.com",
	} {
		err := credential.CheckBaseURL("https://" + host + "/v1")

		require.ErrorIs(t, err, credential.ErrInvalidBaseURL, "%q", host)
		assert.Contains(t, err.Error(), "punycode")
		assert.NotContains(t, err.Error(), "gateway")
	}
}

func TestCheckBaseURLRefusesPlainHTTPWhateverTheHost(t *testing.T) {
	for _, baseURL := range []string{
		"http://gateway.example.com", "http://192.168.1.10:8080", "http://127.0.0.1:9", "http://localhost:8080",
		"http://[::1]:9",
	} {
		err := credential.CheckBaseURL(baseURL)

		require.ErrorIs(t, err, credential.ErrBaseURLInClear, baseURL)
		assert.Contains(t, err.Error(), "give an https one")
		assert.NotContains(t, err.Error(), "gateway")
		assert.NotContains(t, err.Error(), "192.168")
	}
}

func TestCheckBaseURLRefusesTheAddressesOfTheNetworksOfTheServer(t *testing.T) {
	tests := map[string][]string{
		"localhost":           {"localhost", "LOCALHOST", "localhost.", "api.localhost", "a.b.localhost."},
		"loopback":            {"127.0.0.1", "127.255.255.254", "[::1]", "[::ffff:127.0.0.1]", "[::ffff:7f00:1]"},
		"private":             {"10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.0.1", "192.168.255.255", "[fc00::1]", "[fd12:3456::1]", "[::ffff:10.0.0.1]"},
		"shared":              {"100.64.0.1", "100.127.255.254"},
		"link-local":          {"169.254.169.254", "169.254.0.1", "[fe80::1]", "[fe80::1%25en0]", "[febf::1]"},
		"unspecified":         {"0.0.0.0", "[::]", "0.1.2.3"},
		"multicast":           {"224.0.0.1", "239.255.255.250", "[ff02::1]", "[ff05::2]", "[ff01::1]"},
		"broadcast":           {"255.255.255.255"},
		"reserved":            {"240.0.0.1", "250.1.2.3", "255.255.255.254"},
		"protocols":           {"192.0.0.1", "192.0.0.170", "192.0.0.255"},
		"benchmarks":          {"198.18.0.1", "198.19.255.255"},
		"NAT64":               {"[64:ff9b::7f00:1]", "[64:ff9b::127.0.0.1]", "[64:ff9b::a00:1]", "[64:ff9b::a9fe:a9fe]", "[64:ff9b::6440:1]"},
		"NAT64 of a network":  {"[64:ff9b:1::1]", "[64:ff9b:1:ffff::808:808]"},
		"6to4":                {"[2002:7f00:1::1]", "[2002:c0a8:101::1]", "[2002:a9fe:a9fe::]", "[2002:a00:1:ffff::1]"},
		"IPv4-compatible":     {"[::127.0.0.1]", "[::a00:1]", "[::c0a8:101]", "[::a9fe:a9fe]"},
		"IPv4-translated":     {"[::ffff:0:127.0.0.1]", "[::ffff:0:a00:1]", "[::ffff:0:a9fe:a9fe]"},
		"Teredo":              {"[2001::1]", "[2001:0:4136:e378:8000:63bf:3fff:fdd2]"},
		"site-local":          {"[fec0::1]", "[feff:ffff::1]"},
		"numbers of an IPv4":  {"2130706433", "0x7f000001", "0x7f.0.0.1", "127.1", "0177.0.0.1", "017700000001", "127.000.000.001", "gateway.0x"},
		"an address in a URL": {"[::ffff:192.168.1.1]:8443", "10.0.0.1:443"},
	}
	for kind, hosts := range tests {
		for _, host := range hosts {
			t.Run(kind+" "+host, func(t *testing.T) {
				err := credential.CheckBaseURL("https://" + host + "/v1")

				require.ErrorIs(t, err, credential.ErrBaseURLRefused)
				assert.NotContains(t, err.Error(), host)
			})
		}
	}
}
