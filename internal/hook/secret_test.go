package hook_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

// prefixes returns the first 32 bytes of each line, those that would say a line reached the server.
func prefixes(lines []string) []string {
	fragments := make([]string, len(lines))
	for i, l := range lines {
		fragments[i] = l[:32]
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
	t.Parallel()
	key, lines := armoredKey()
	for name, filter := range map[string]capture.SecretFilter{"the patterns": patterns.New(), "a filter that sees no key": plain{}} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.parts.Filter = filter
			m.message("Export the signing key.")
			m.tool("Bash", map[string]any{"command": "gpg --export-secret-keys --armor"}, noise(500)+key)

			m.answer("Exported.")

			m.sentNone(prefixes(lines)...)
		})
	}
}

func TestTheDataOfASecretPrintedBeforeItsKindNeverReachesTheServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	dsn := base64.StdEncoding.EncodeToString([]byte("postgres://app:" + "hunter2-garden" + "@db:5432/garden"))
	printed, err := json.MarshalIndent(map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"type":       "Opaque",
		"data":       map[string]any{"dsn": dsn, "zz-ca.crt": strings.Repeat("Q0VSVElGSUNBVEU", 600)[:9000]},
		"metadata": map[string]any{
			"name": "db", "namespace": "default", "annotations": map[string]any{"note": strings.Repeat("x ", 8000)},
		},
	}, "", "    ")
	require.NoError(t, err)
	require.Less(t, strings.Index(string(printed), dsn), strings.Index(string(printed), `"kind"`), "the data comes before the kind")
	require.NotContains(t, patterns.New().Redact(string(printed)), dsn, "the filter recognizes the data of the whole Secret")
	m.message("Why does the app not reach its database?")
	m.tool("Bash", map[string]any{"command": "oc get secret db -o json"}, string(printed))

	m.answer("Its password changed.")

	m.sentNone(dsn)
}

func TestTheOutputOfACommandOfSecretsAmidALongInputNeverReachesTheServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	password := "Vq8" + "-mT2r-" + "Lp5w"
	steps := strings.Repeat("echo building the release of the planner; ", 250)
	m.message("Deploy the planner.")
	m.tool("Bash", map[string]any{"command": steps + "security find-generic-password -s deploy -w; " + steps}, password)

	m.answer("Deployed.")

	m.sentNone(password)
	assert.Equal(t, capture.DroppedOutput, m.lastTrace().GetActions()[0].GetOutput())
}

func TestTheNameOfAToolNeverSendsASecret(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.message("List the issues of the planner.")
	m.tool("mcp__"+githubToken+"__list_issues", map[string]any{"repo": "golang/go"}, "[]")

	m.answer("There are none.")

	m.sentNone(githubToken)
	assert.Equal(t, "mcp__[redacted github token]__list_issues", m.lastTrace().GetActions()[0].GetTool())
}

func TestAKeyANotebookKeepsLineByLineNeverReachesTheServer(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	lines := base64Lines(7, 12)
	source := []string{"import os\n", "KEY = \"\"\"\n", "-----BEGIN " + "RSA PRIVATE KEY-----\n"}
	for _, l := range lines {
		source = append(source, l+"\n")
	}
	source = append(source, "-----END "+"RSA PRIVATE KEY-----\n", "\"\"\"\n")
	notebook, err := json.MarshalIndent(map[string]any{
		"cells":    []any{map[string]any{"cell_type": "code", "execution_count": nil, "metadata": map[string]any{}, "outputs": []any{}, "source": source}},
		"metadata": map[string]any{}, "nbformat": 4, "nbformat_minor": 5,
	}, "", " ")
	require.NoError(t, err)
	m.message("What does the notebook load?")
	m.tool("Bash", map[string]any{"command": "cat analysis.ipynb"}, string(notebook))

	m.answer("A key.")

	m.sentNone(prefixes(lines)...)
}

// literal is a secret filter that recognizes a private key in PEM and the token of the tests as
// they are written, and none of their characters a JSON escapes.
type literal struct{}

var pem = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]+-----.*?-----END [A-Z ]+-----`)

func (literal) Redact(text string) string {
	return strings.ReplaceAll(pem.ReplaceAllString(text, capture.Marker("private key")), githubToken, capture.Marker("github token"))
}

func (literal) NamesSecretFile(string) bool { return false }

func TestNoSecretOfANotebookAmidItsKeysReachesTheServer(t *testing.T) {
	t.Parallel()
	first, second := base64Lines(11, 12), base64Lines(13, 12)
	key := func(lines []string) []string {
		block := []string{"-----BEGIN " + "RSA PRIVATE KEY-----\n"}
		for _, l := range lines {
			block = append(block, l+"\n")
		}
		return append(block, "-----END "+"RSA PRIVATE KEY-----\n")
	}
	// The token goes as it is on a line, and escaped on a line of JSON, which the cleaner reads as
	// JSON on its own.
	escaped := `{"note": "\u0067` + githubToken[1:] + `"}` + "\n"
	source := append(key(first), "TOKEN = \""+githubToken+"\"\n", escaped)
	source = append(source, key(second)...)
	notebook, err := json.MarshalIndent(map[string]any{
		"cells":    []any{map[string]any{"cell_type": "code", "execution_count": nil, "metadata": map[string]any{}, "outputs": []any{}, "source": source}},
		"metadata": map[string]any{}, "nbformat": 4, "nbformat_minor": 5,
	}, "", " ")
	require.NoError(t, err)
	for name, filter := range map[string]capture.SecretFilter{"the patterns": patterns.New(), "a filter that reads no escape": literal{}} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.parts.Filter = filter
			m.message("What does the notebook load?")
			m.tool("Bash", map[string]any{"command": "cat keys.ipynb"}, string(notebook))

			m.answer("Two keys and a token.")

			m.sentNone(append(append(prefixes(first), prefixes(second)...), githubToken[1:])...)
		})
	}
}

// secretYAML is what kubectl get secret db -o yaml prints: its data, a DSN and a keystore of size
// bytes, before its kind; and the DSN as the Secret holds it.
func secretYAML(size int) (string, string) {
	dsn := base64.StdEncoding.EncodeToString([]byte("postgres://app:" + "hunter2-garden" + "@db:5432/garden"))
	keystore := strings.Repeat("S2V5c3RvcmU", size/11+1)[:size]
	return "apiVersion: v1\ndata:\n  dsn: " + dsn + "\n  keystore.jks: " + keystore +
		"\nkind: Secret\nmetadata:\n  name: db\n  namespace: default\ntype: Opaque\n", dsn
}

// recalledNone asserts that the server was asked for recalls, and that none of them holds any of
// fragments.
func (m *machine) recalledNone(fragments ...string) {
	m.t.Helper()
	m.server.mu.Lock()
	defer m.server.mu.Unlock()
	require.NotEmpty(m.t, m.server.started, "the recall starts")
	for _, req := range m.server.started {
		data, err := proto.Marshal(req)
		require.NoError(m.t, err)
		for _, fragment := range fragments {
			if strings.Contains(string(data), fragment) {
				m.t.Errorf("%q reached the recall of turn %d", fragment, req.GetTurnIndex())
			}
		}
	}
}

func TestTheDataOfASecretAnEarlierMessageHoldsNeverReachesTheRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	secret, dsn := secretYAML(30000)
	require.NotContains(t, patterns.New().Redact(secret), dsn, "the filter recognizes the data of the whole Secret")
	m.message("Why does the app not reach its database? Its Secret:\n" + secret + noise(800))
	m.answer("Its password changed.")

	m.message("And now?")

	m.recalledNone(dsn)
}

func TestTheDataOfASecretALongMessageHoldsNeverReachesTheRecall(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	secret, dsn := secretYAML(150_000)

	m.message("Why does the app not reach its database? Its Secret:\n" + secret + noise(5000))

	m.recalledNone(dsn)
}

func TestAKeyALogKeepsLineByLineNeverReachesTheServer(t *testing.T) {
	t.Parallel()
	lines := base64Lines(17, 12)
	key := append(append([]string{"-----BEGIN " + "RSA PRIVATE KEY-----"}, lines...), "-----END "+"RSA PRIVATE KEY-----")
	var entries, mixed []any
	for i, l := range key {
		entries = append(entries, map[string]any{"level": "info", "line": l})
		mixed = append(mixed, l, i)
	}
	for name, value := range map[string]any{"objects": entries, "a list of lines and numbers": mixed} {
		output, err := json.Marshal(value)
		require.NoError(t, err)
		for filter, f := range map[string]capture.SecretFilter{"the patterns": patterns.New(), "a filter that reads no escape": literal{}} {
			t.Run(name+" through "+filter, func(t *testing.T) {
				m := newMachine(t)
				m.parts.Filter = f
				m.message("What did the deploy log?")
				m.tool("Bash", map[string]any{"command": "cat deploy.json"}, string(output))

				m.answer("A key.")

				m.sentNone(prefixes(lines)...)
			})
		}
	}
}
