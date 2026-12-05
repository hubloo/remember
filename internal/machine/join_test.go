package machine_test

import (
	"bytes"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

func TestJoinPairsTheMachineAndKeepsItsPairing(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t), "--name", "laptop"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "This machine joined the server at "+n.url+", as laptop, for ada.\n"+
		"Next, plug Remember into your agent: remember setup claude-code\n", r.out)
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	assert.Equal(t, n.url, p.Server)
	assert.Equal(t, "ada", p.Person.Name)
	info, err := os.Stat(filepath.Join(home.ClientDir(), file.KeyFile))
	require.NoError(t, err, "the key of the machine")
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	assert.Equal(t, publicKey(t, home), *n.paired.Load())
	assertNoJoinLeft(t, home)
}

func TestJoinNamesTheMachineAfterItsHost(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t)})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, ", as "+host+", for ada.\n")
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	assert.Equal(t, host, p.Machine.Name)
}

func TestJoinShowsALongHostNameShort(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	long := "build-" + strings.Repeat("0123456789abcdef", 4) + ".local"
	d := deps(t)
	d.Hostname = func() (string, error) { return long, nil }

	r := runDeps(t, nil, []string{"join", n.code(t)}, d)

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, ", as "+long[:64]+"…, for ada.\n")
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	assert.Equal(t, long, p.Machine.Name, "the server takes the whole name")
}

func TestJoinNeedsTheHostNameWithoutAName(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	d := deps(t)
	d.Hostname = func() (string, error) { return "", errors.New("no host name") }

	r := runDeps(t, nil, []string{"join", n.code(t)}, d)

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Equal(t, "remember: read the name of this machine, or give one with --name: no host name\n", r.errOut)
	assert.Nil(t, n.paired.Load(), "nothing was sent")
	assert.NoDirExists(t, home.Dir, "no key was made")
}

func TestJoinRefusesAHostNameNoMachineMayHave(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	d := deps(t)
	d.Hostname = func() (string, error) { return strings.Repeat("a", 256), nil }

	r := runDeps(t, nil, []string{"join", n.code(t)}, d)

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "INVALID_ARGUMENT: a machine is named with")
	assert.Contains(t, r.errOut, "; give one with --name\n")
	assert.Nil(t, n.paired.Load(), "nothing was sent")
	assert.NoDirExists(t, home.Dir, "no key was made")
}

func TestJoinMakesANewKeyForEachJoin(t *testing.T) {
	home := homes(t)
	newNetwork(t, api{}).pairHome(t, home)
	before := publicKey(t, home)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t)})

	require.Equal(t, 0, r.code, r.errOut)
	after := publicKey(t, home)
	assert.NotEqual(t, before, after, "a server never takes back the key of a machine it removed")
	assert.Equal(t, after, *n.paired.Load(), "the key the server took is the key of the machine")
	assertNoJoinLeft(t, home)
}

func TestJoinKeepsTheKeyAndThePairingTheServerRefusesToReplace(t *testing.T) {
	home := homes(t)
	before := newNetwork(t, api{})
	before.pairHome(t, home)
	key := publicKey(t, home)

	r := run(t, []string{"join", wrongSecret(t, newNetwork(t, api{}))})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, key, publicKey(t, home))
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	assert.Equal(t, before.url, p.Server)
	assertNoJoinLeft(t, home)
}

// publicKey is the public key of the machine of home, as its key store reads it.
func publicKey(t *testing.T, home config.Home) []byte {
	t.Helper()
	key, err := file.New(home.ClientDir()).PublicKey(t.Context())
	require.NoError(t, err)
	return key
}

// assertNoJoinLeft asserts that a join left nothing of its own in the folder of the client.
func assertNoJoinLeft(t *testing.T, home config.Home) {
	t.Helper()
	entries, err := os.ReadDir(home.ClientDir())
	require.NoError(t, err)
	for _, e := range entries {
		assert.False(t, strings.HasPrefix(e.Name(), ".join-"), e.Name())
	}
}

func TestJoinRefusesACodeUsedOrWrong(t *testing.T) {
	n := newNetwork(t, api{})
	code := n.code(t)
	homes(t)
	require.Equal(t, 0, run(t, []string{"join", code}).code)

	for name, c := range map[string]string{
		"used":  code,
		"wrong": wrongSecret(t, newNetwork(t, api{})),
	} {
		homes(t)

		r := run(t, []string{"join", c})

		assert.Equal(t, cli.ExitRefused, r.code, name)
		assert.Equal(t, "remember: PAIRING_REFUSED: the code is wrong, used or expired: "+
			"ask for a new one with `remember pair` on the server\n", r.errOut, name)
		assert.Empty(t, r.out, name)
	}
}

// wrongSecret is a code of n, pending, whose secret is not the one of the code.
func wrongSecret(t *testing.T, n *network) string {
	t.Helper()
	code, err := client.ParseCode(n.code(t))
	require.NoError(t, err)
	code.Secret = make([]byte, client.SecretSize)
	return encodeCode(t, code)
}

func TestJoinRefusesATextThatIsNoCode(t *testing.T) {
	home := homes(t)

	r := run(t, []string{"join", "remember1:not-a-code"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "INVALID_PAIRING_CODE")
	assert.NotContains(t, r.errOut, "not-a-code", "a code is never quoted")
	assert.NoDirExists(t, home.Dir)
}

func TestJoinRefusesACodeOfAServerReachedThroughCloudflare(t *testing.T) {
	homes(t)
	code := encodeCode(t, &rememberv1.PairingCode{
		Address: "https://memory.example.com", Mode: rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE,
		CodeId: "code-1", Secret: secret,
	})

	r := run(t, []string{"join", code})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "UNSUPPORTED_MODE")
}

func TestJoinSaysWhenTheServerIsUnreachable(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	code, err := client.ParseCode(n.code(t))
	require.NoError(t, err)
	code.Address = "https://" + closedAddress(t)

	r := run(t, []string{"join", encodeCode(t, code)})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: the server at "+code.GetAddress()+
		" is unreachable, check the network and that the server runs: ")
	assert.Contains(t, r.errOut, "UNREACHABLE")
}

// closedAddress is an address of the loopback nothing listens on.
func closedAddress(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := ln.Addr().String()
	require.NoError(t, ln.Close())
	return address
}

func TestJoinRefusesAServerWithoutThePinnedKey(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	code, err := client.ParseCode(n.code(t))
	require.NoError(t, err)
	code.ServerKeyId = transport.FingerprintOf([]byte("another key")).String()

	r := run(t, []string{"join", encodeCode(t, code)})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "remember: the server at "+n.url+" does not hold the key this machine pinned, nothing was sent to it: ")
	assert.Nil(t, n.paired.Load())
}

func TestJoinSaysWhenTheServerTakesNoMoreJoins(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	n.limited.Store(true)

	r := run(t, []string{"join", n.code(t)})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: RATE_LIMITED: the server at "+n.url+" takes no more joins for now: try again in a minute\n", r.errOut)
}

func TestJoinSaysWhichServerItNoLongerReaches(t *testing.T) {
	home := homes(t)
	before := newNetwork(t, api{})
	before.pairHome(t, home)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t), "--name", "laptop"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "This machine joined the server at "+n.url+", as laptop, for ada.\n"+
		"It no longer reaches the server at "+before.url+".\n"+
		"Next, plug Remember into your agent: remember setup claude-code\n", r.out)
}

func TestJoinRefusesAPairingOthersCanWrite(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t)})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "PAIRING_EXPOSED")
	assert.Nil(t, n.paired.Load())
}

func TestJoinNeedsAHome(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	t.Setenv("REMEMBER_HOME", "relative")

	r := run(t, []string{"join", n.code(t)})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
}

func TestJoinReportsAWriterThatFails(t *testing.T) {
	for writes := range 3 {
		home := homes(t)
		newNetwork(t, api{}).pairHome(t, home)
		n := newNetwork(t, api{})

		code := execute(t, []string{"join", n.code(t)}, &failAfter{n: writes})

		assert.Equal(t, cli.ExitFailed, code, writes)
	}
}

func TestJoinReadsTheCodeOnItsInput(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})

	r := runWith(t, bytes.NewBufferString("  "+n.code(t)+"\nthe rest\n"), []string{"join", "--name", "laptop"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, "This machine joined the server at "+n.url+", as laptop, for ada.\n")
	assert.Empty(t, r.errOut, "no prompt where nobody types")
	assert.Equal(t, publicKey(t, home), *n.paired.Load())
}

func TestJoinRefusesAnInputWithoutACode(t *testing.T) {
	for want, input := range map[string]string{
		"give the code `remember pair` printed on the server, as the argument or on the input": " \n",
		"the input holds no code: a code is far shorter":                                       strings.Repeat("a", 5000),
	} {
		home := homes(t)

		r := runWith(t, bytes.NewBufferString(input), []string{"join"})

		assert.Equal(t, cli.ExitRefused, r.code, want)
		assert.Equal(t, "remember: "+want+"\n", r.errOut)
		assert.NoDirExists(t, home.Dir, want)
	}
}

func TestJoinRefusesANameNoMachineMayHave(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t), "--name", "lap\ttop"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, `remember: the name "lap\ttop": INVALID_ARGUMENT: a machine is named with`)
	assert.Contains(t, r.errOut, "; give another with --name\n")
	assert.Nil(t, n.paired.Load(), "nothing was sent")
	assert.NoDirExists(t, home.Dir, "no key was made")
}

func TestJoinSaysWhatTheServerRefusedPrintable(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	n.invalid.Store(true)

	r := run(t, []string{"join", n.code(t), "--name", "laptop"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "remember: POST /v1/join: INVALID_ARGUMENT (400): the name is ")
	assert.NotContains(t, r.errOut, "\x1b")
	assert.NotContains(t, r.errOut, "\x07")
}

func TestJoinShowsTheNamesOfTheServerPrintableAndShort(t *testing.T) {
	homes(t)
	n := newNetwork(t, api{})
	name := "\x1b]8;;https://example.com\x07ada\x1b]8;;\x07\u202e" + strings.Repeat("a", 80)
	n.person.Store(&name)

	r := run(t, []string{"join", n.code(t), "--name", "laptop"})

	require.Equal(t, 0, r.code, r.errOut)
	shown := "?]8;;https://example.com?ada?]8;;??"
	assert.Contains(t, r.out, ", as laptop, for "+shown+strings.Repeat("a", 64-len(shown))+"….\n")
}

func TestJoinReplacesAPairingItCannotRead(t *testing.T) {
	for name, pairing := range map[string]string{
		"not json":     "not json",
		"another mode": `{"server": "https://memory.example.com", "mode": "cloudflare"}`,
	} {
		home := homes(t)
		require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte(pairing), 0o600))
		n := newNetwork(t, api{})

		r := run(t, []string{"join", n.code(t), "--name", "laptop"})

		require.Equal(t, 0, r.code, name+": "+r.errOut)
		assert.Contains(t, r.out, "It replaces the pairing this remember could not read.\n", name)
		p, err := client.ReadPairing(home.ClientDir())
		require.NoError(t, err, name)
		assert.Equal(t, n.url, p.Server, name)
	}
}

func TestJoinKeepsTheNewKeyWhenItCannotPutItInPlace(t *testing.T) {
	home := homes(t)
	blocked := filepath.Join(home.ClientDir(), client.PairingFile)
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "inside"), 0o700))
	n := newNetwork(t, api{})

	r := run(t, []string{"join", n.code(t), "--name", "laptop"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: the server took the new key of this machine, which "+home.ClientDir()+"/.join-")
	assert.Contains(t, r.errOut, "keeps with its pairing: move key.pem, cert.pem and pairing.json from it into "+home.ClientDir()+": ")
	assert.Equal(t, publicKey(t, home), *n.paired.Load(), "the key in place is the one the server took")
	kept, err := filepath.Glob(filepath.Join(home.ClientDir(), ".join-*", client.PairingFile))
	require.NoError(t, err)
	require.Len(t, kept, 1, "the pairing stays in the folder of the join")
	p, err := client.ReadPairing(filepath.Dir(kept[0]))
	require.NoError(t, err)
	assert.Equal(t, n.url, p.Server)
}
