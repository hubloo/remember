package machine_test

import (
	"net/http"
	"os"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

func TestStatusTellsTheServerOfThisMachine(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{})

	r := run(t, []string{"status"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "server   this machine, over "+home.Socket()+"\n"+
		"paired   with no server: acting for the owner of this one\n"+
		"answers  remember v0.3.0 (go1.27.1), api v1\n"+
		"queued   nothing\n", r.out)
	assert.Empty(t, r.errOut)
}

func TestStatusTellsTheServerTheMachineIsPairedWith(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)

	r := run(t, []string{"status"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "server   "+n.url+"\n"+
		"paired   as laptop, for ada\n"+
		"answers  remember v0.3.0 (go1.27.1), api v1\n"+
		"queued   nothing\n", r.out)
}

func TestStatusExitsFourWhenTheServerIsUnreachable(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)
	n.stop(t)

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Equal(t, "server   "+n.url+"\n"+
		"paired   as laptop, for ada\n"+
		"answers  no: unreachable\n"+
		"queued   nothing\n", r.out)
	assert.Contains(t, r.errOut, "remember: the server at "+n.url+" is unreachable, check the network and that the server runs: ")

	homes(t)

	local := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, local.code)
	assert.Contains(t, local.out, "answers  no: unreachable\n")
	assert.Contains(t, local.errOut, "pair this machine with a server with `remember join <code>`")
}

func TestStatusCountsWhatWaitsForTheServer(t *testing.T) {
	home := homes(t)
	queue := files.New(home.Queue(), 0, zerolog.Nop())
	for _, session := range []string{"session-1", "session-1", "session-2"} {
		require.NoError(t, queue.Append(t.Context(), session, []byte("a turn")))
	}

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, r.code, "the server is unreachable")
	assert.Contains(t, r.out, "answers  no: unreachable\n"+
		"queued   3 records of 2 sessions wait for the server\n")
}

func TestStatusSaysWhenTheQueuesCannotBeRead(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{})
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(home.Queue(), []byte("no folder"), 0o600))

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.out, "answers  remember v0.3.0 (go1.27.1), api v1\n"+
		"queued   unknown: the queues cannot be read\n")
	assert.Contains(t, r.errOut, "remember: read the queues of the sessions: ")
}

func TestStatusSaysWhenTheServerServesAnotherAPI(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{versionRoute: serving("v2", "v3")})

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Contains(t, r.out, "answers  remember v0.3.0 (go1.27.1), api v2, v3, not the v1 of this remember\n")
	assert.Equal(t, "remember: INCOMPATIBLE_API: the server of this machine serves the api v2, v3, "+
		"and this remember speaks v1: update the older one\n", r.errOut)
}

func TestStatusPrintsNothingOfTheServerThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{versionRoute: func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.GetVersionResponse{
			Version: "v0.3.0\x1b]52;c;cm0gLXJmIH4=\x07", Go: "\x1b[2Jgo1.27.1", ApiVersions: []string{"v1", "v9\x1b]8;;https://example.com\x07"},
		})
	}})

	r := run(t, []string{"status"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, "answers  remember v0.3.0?]52;c;cm0gLXJmIH4=? (?[2Jgo1.27.1), api v1, v9?]8;;https://example.com?\n")
	assert.NotContains(t, r.out, "\x1b")
}

func TestStatusSaysWhenTheServerNoLongerKnowsTheMachine(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)
	n.paired.Store(nil)

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.out, "answers  no: it does not know this machine\n")
	assert.Contains(t, r.errOut, "does not know this machine, pair it again with `remember join`")
}

func TestStatusRefusesAServerWithoutThePinnedKey(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	p.ServerKey = transport.FingerprintOf([]byte("another key"))
	require.NoError(t, client.WritePairing(home.ClientDir(), p))

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.out, "answers  no: it does not hold the key this machine pinned\n")
	assert.Contains(t, r.errOut, "UNPINNED_SERVER")
}

func TestStatusReportsAFailureOfTheServer(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{versionRoute: failing(http.StatusInternalServerError, "INTERNAL")})

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Contains(t, r.out, "answers  no: it failed\n")
	assert.Equal(t, "remember: GET /v1/version: INTERNAL (500): it failed\n", r.errOut)
}

func TestStatusNeedsAHomeAndAPairing(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	exposed := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, exposed.code)
	assert.Contains(t, exposed.errOut, "PAIRING_EXPOSED")
	assert.Empty(t, exposed.out)

	t.Setenv("REMEMBER_HOME", "relative")

	relative := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, relative.code)
	assert.Contains(t, relative.errOut, "INVALID_HOME")
}

func TestStatusReportsAWriterThatFails(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{})

	code := execute(t, []string{"status"}, &failAfter{n: 1})

	assert.Equal(t, cli.ExitFailed, code)
}
