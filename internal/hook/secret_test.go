package hook_test

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
)

// sentNone asserts that the server was sent a turn, and that no request it was sent holds any of
// fragments.
func (m *machine) sentNone(fragments ...string) {
	m.t.Helper()
	m.server.mu.Lock()
	defer m.server.mu.Unlock()
	require.NotEmpty(m.t, m.server.submitted, "the turn is sent")
	for _, req := range m.server.submitted {
		data, err := proto.Marshal(req)
		require.NoError(m.t, err)
		for _, fragment := range fragments {
			if strings.Contains(string(data), fragment) {
				m.t.Errorf("%q reached the server", fragment)
			}
		}
	}
}

// prefixes returns the first n bytes of each line, those that would say a line reached the server.
func prefixes(lines []string, n int) []string {
	fragments := make([]string, len(lines))
	for i, l := range lines {
		fragments[i] = l[:n]
	}
	return fragments
}

// base64Lines returns n lines of random base64 of 64 characters, as a private key holds them.
func base64Lines(seed uint64, n int) []string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	random := rand.New(rand.NewPCG(seed, seed+1))
	lines := make([]string, n)
	for i := range lines {
		line := make([]byte, 64)
		for j := range line {
			line[j] = alphabet[random.IntN(len(alphabet))]
		}
		lines[i] = string(line)
	}
	return lines
}

// armoredKey is what gpg --export-secret-keys --armor prints: a private key of 300 lines of
// base64, about 20 KB, its checksum line before its last; and the lines of the key.
func armoredKey() (string, []string) {
	lines := base64Lines(5, 300)
	return "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n\n" + strings.Join(lines, "\n") + "\n=" + lines[0][:4] +
		"\n-----END PGP " + "PRIVATE KEY BLOCK-----\n", lines
}

// noise returns n lines of a build.
func noise(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %03d of the build of the planner\n", i)
	}
	return b.String()
}

func TestNoPartOfAKeyLongerThanTheCutsOfItsOutputReachesTheServer(t *testing.T) {
	key, lines := armoredKey()
	for name, filter := range map[string]capture.SecretFilter{"the patterns": patterns.New(), "a filter that sees no key": plain{}} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.parts.Filter = filter
			m.message("Export the signing key.")
			m.tool("Bash", map[string]any{"command": "gpg --export-secret-keys --armor"}, noise(500)+key)

			m.answer("Exported.")

			m.sentNone(prefixes(lines, 32)...)
		})
	}
}
