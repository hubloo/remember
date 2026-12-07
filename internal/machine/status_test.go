package machine_test

import (
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
	"github.com/hubloo/remember/pkg/version"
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

func TestStatusRefusesAHomeWithoutAPairingWhoseSocketDoesNotFit(t *testing.T) {
	home := longHomes(t)

	r := run(t, []string{"status"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
	assert.Contains(t, r.errOut, home.Socket())
	assert.Empty(t, r.out)
	assert.NoDirExists(t, home.Dir, "nothing is made")
}

func TestStatusReportsAWriterThatFails(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{})

	code := execute(t, []string{"status"}, &failAfter{n: 1})

	assert.Equal(t, cli.ExitFailed, code)
}

// hostDefault is how long status --json waits for the server unless given a --timeout.
const hostDefault = 3 * time.Second

// thisVersion is the version of the remember of the tests, as status --json names it.
func thisVersion() string {
	return version.Current().Version
}

func TestStatusJSONSaysAHomeWithoutAPairingAndWritesNothing(t *testing.T) {
	home := homes(t)

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"queued":0,"problem":"NOT_PAIRED"}`+"\n", r.out)
	assert.Empty(t, r.errOut)
	assert.NoDirExists(t, home.Dir)
}

func TestStatusJSONAsksNoServerWithoutAPairing(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{versionRoute: func(w http.ResponseWriter, r *http.Request) {
		t.Error("the server of this machine is asked")
		serving("v1")(w, r)
	}})
	queue := files.New(home.Queue(), 0, zerolog.Nop())
	for _, session := range []string{"session-1", "session-1", "session-2"} {
		require.NoError(t, queue.Append(t.Context(), session, []byte("a turn")))
	}

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.JSONEq(t, `{"version":"`+thisVersion()+`","paired":false,"queued":3,"problem":"NOT_PAIRED"}`, r.out)
}

func TestStatusJSONTellsTheServerOfThePairing(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"server":"`+n.url+`","person":"ada","machine":"laptop",`+
		`"answers":true,"server_version":"v0.3.0","api":"v1","queued":0,"problem":""}`+"\n", r.out)
	assert.Empty(t, r.errOut)
}

func TestAHostJoinsAHomeWhoseSocketDoesNotFitAndReadsItsStatus(t *testing.T) {
	home := longHomes(t)
	n := newNetwork(t, api{})

	before := run(t, []string{"status", "--json"})
	joined := run(t, []string{"join", n.code(t), "--name", "laptop"})
	after := run(t, []string{"status", "--json"})

	require.Equal(t, 0, before.code, before.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"queued":0,"problem":"NOT_PAIRED"}`+"\n", before.out)
	require.Equal(t, 0, joined.code, joined.errOut)
	assert.Contains(t, joined.out, "This machine joined the server at "+n.url+", as laptop, for ada.\n")
	require.Equal(t, 0, after.code, after.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"server":"`+n.url+`","person":"ada","machine":"laptop",`+
		`"answers":true,"server_version":"v0.3.0","api":"v1","queued":0,"problem":""}`+"\n", after.out)
	assert.NoDirExists(t, home.ServerDir(), "a home paired over the network never opens the socket")
}

func TestStatusJSONNamesWhatKeepsTheServerFromTheMachine(t *testing.T) {
	for name, c := range map[string]struct {
		routes  api
		change  func(t *testing.T, n *network, home config.Home)
		problem string
	}{
		"stopped": {change: func(t *testing.T, n *network, _ config.Home) { n.stop(t) }, problem: "UNREACHABLE"},
		"failing": {routes: api{versionRoute: failing(http.StatusInternalServerError, "INTERNAL")}, problem: "UNREACHABLE"},
		"another key": {change: func(t *testing.T, _ *network, home config.Home) {
			p, err := client.ReadPairing(home.ClientDir())
			require.NoError(t, err)
			p.ServerKey = transport.FingerprintOf([]byte("another key"))
			require.NoError(t, client.WritePairing(home.ClientDir(), p))
		}, problem: "UNREACHABLE"},
		"machine removed": {change: func(_ *testing.T, n *network, _ config.Home) { n.paired.Store(nil) }, problem: "NOT_PAIRED"},
	} {
		home := homes(t)
		n := newNetwork(t, c.routes)
		n.pairHome(t, home)
		if c.change != nil {
			c.change(t, n, home)
		}

		r := run(t, []string{"status", "--json"})

		require.Equal(t, 0, r.code, "%s: %s", name, r.errOut)
		assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"server":"`+n.url+`","person":"ada","machine":"laptop",`+
			`"answers":false,"queued":0,"problem":"`+c.problem+`"}`+"\n", r.out, name)
		assert.Empty(t, r.errOut, name)
	}
}

func TestStatusJSONGivesUpOnAServerThatDoesNotAnswerInTime(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{versionRoute: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }})
	n.pairHome(t, home)

	start := time.Now()
	r := run(t, []string{"status", "--json", "--timeout", "100ms"})
	elapsed := time.Since(start)

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"answers":false,"queued":0,"problem":"UNREACHABLE"}`)
	assert.Less(t, elapsed, hostDefault, "it waits what --timeout gives")
}

func TestStatusJSONSaysWhenTheServerServesAnotherAPI(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{versionRoute: serving("v2", "v3")})
	n.pairHome(t, home)

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"answers":true,"server_version":"v0.3.0","api":"v2, v3","queued":0,"problem":"INCOMPATIBLE"}`)
}

func TestStatusJSONPrintsNothingThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{versionRoute: func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.GetVersionResponse{Version: "v0.3.0\u009b2J", ApiVersions: []string{"v1"}})
	}})
	n.pairHome(t, home)
	p, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	p.Person.Name, p.Machine.Name = "ada\u202e\x1b]52;c;cm0gLXJmIH4=\x07", "laptop\x1b[2J"+strings.Repeat("x", 60)
	require.NoError(t, client.WritePairing(home.ClientDir(), p))

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"person":"ada]52;c;cm0gLXJmIH4=","machine":"laptop[2J`+strings.Repeat("x", 55)+`…",`+
		`"answers":true,"server_version":"v0.3.02J",`, "without the controls, the override of direction, past 64 characters")
}

func TestStatusJSONFailsOnAHomeItCannotRead(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	exposed := run(t, []string{"status", "--json"})

	assert.Equal(t, cli.ExitMachine, exposed.code)
	assert.Contains(t, exposed.errOut, "PAIRING_EXPOSED")
	assert.Empty(t, exposed.out)

	home = homes(t)
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(home.Queue(), []byte("no folder"), 0o600))

	unreadable := run(t, []string{"status", "--json"})

	assert.Equal(t, cli.ExitMachine, unreadable.code)
	assert.Contains(t, unreadable.errOut, "remember: read the queues of the sessions: ")
	assert.Empty(t, unreadable.out)
}

func TestStatusRefusesATimeoutThatIsNotAboveZero(t *testing.T) {
	homes(t)
	for _, args := range [][]string{{"status", "--json", "--timeout", "0s"}, {"status", "--timeout", "-1s"}} {
		r := run(t, args)

		assert.Equal(t, cli.ExitRefused, r.code, args)
		assert.Equal(t, "remember: the --timeout of status is a duration above zero, such as 3s\n", r.errOut, args)
	}
}

func TestStatusWaitsForTheTimeoutItIsGiven(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{versionRoute: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }})
	n.pairHome(t, home)

	start := time.Now()
	r := run(t, []string{"status", "--timeout", "100ms"})
	elapsed := time.Since(start)

	assert.NotEqual(t, 0, r.code)
	assert.Contains(t, r.out, "answers  no: ")
	assert.Less(t, elapsed, hostDefault, "it waits what --timeout gives, not its 10 s")
}

func TestStatusJSONReportsAWriterThatFails(t *testing.T) {
	homes(t)

	code := execute(t, []string{"status", "--json"}, &failAfter{n: 0})

	assert.Equal(t, cli.ExitFailed, code)
}

func TestStatusJSONFailsOnAKeyOthersCanRead(t *testing.T) {
	home := homes(t)
	newNetwork(t, api{}).pairHome(t, home)
	require.NoError(t, os.Chmod(home.ClientDir(), 0o755)) //nolint:gosec // the test exposes it

	r := run(t, []string{"status", "--json"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "KEY_EXPOSED")
	assert.Empty(t, r.out)
}

func TestStatusJSONSaysAMachineWithoutItsKeyIsNotPairedAndMakesNone(t *testing.T) {
	home := homes(t)
	newNetwork(t, api{}).pairHome(t, home)
	key := filepath.Join(home.ClientDir(), file.KeyFile)
	require.NoError(t, os.Remove(key))

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"paired":true,`)
	assert.Contains(t, r.out, `"answers":false,"queued":0,"problem":"NOT_PAIRED"}`)
	assert.NoFileExists(t, key)
}

func TestStatusJSONTakesAPairingItCannotReadForNone(t *testing.T) {
	home := homes(t)
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("not json"), 0o600))

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"queued":0,"problem":"NOT_PAIRED"}`+"\n", r.out)
}

func TestStatusJSONSaysAPairingInAModeItDoesNotSpeakIsIncompatible(t *testing.T) {
	home := homes(t)
	newNetwork(t, api{}).pairHome(t, home)
	path := filepath.Join(home.ClientDir(), client.PairingFile)
	pairing := readJSON(t, path)
	pairing["mode"] = "cloudflare"
	data, err := json.Marshal(pairing)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"queued":0,"problem":"INCOMPATIBLE"}`+"\n", r.out)
}

func TestStatusJSONLeavesOutTheQueuesItDoesNotCountInTime(t *testing.T) {
	home := homes(t)
	require.NoError(t, files.New(home.Queue(), 0, zerolog.Nop()).Append(t.Context(), "session-1", []byte("a turn")))
	// The lock of the folder of the queues, which every reader of the queues waits for.
	lock, err := os.OpenFile(filepath.Join(home.Queue(), ".lock"), os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))

	start := time.Now()
	r := run(t, []string{"status", "--json", "--timeout", "100ms"})
	elapsed := time.Since(start)

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"problem":"NOT_PAIRED"}`+"\n", r.out)
	assert.Less(t, elapsed, hostDefault, "it counts within what --timeout gives")
}

// listing answers the credentials of statuses on GET /v1/credentials.
func listing(statuses ...*rememberv1.CredentialsStatus) api {
	return api{"GET /v1/credentials": func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.ListCredentialsResponse{Credentials: statuses})
	}}
}

// own are credentials the person gave, at givenAt, for a gateway, failing at failedAt for why
// unless why is empty.
func own(why string) *rememberv1.CredentialsStatus {
	c := &rememberv1.CredentialsStatus{Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), BaseUrlHost: "gateway.example.com"}
	if why != "" {
		c.FailedAt, c.Failure = timestamppb.New(failedAt), why
	}
	return c
}

func TestStatusTellsWhoseCredentialsTheWorkOfThePersonRunsWith(t *testing.T) {
	tests := map[string]struct {
		routes api
		line   string
	}{
		"the server's": {
			routes: listing(&rememberv1.CredentialsStatus{Type: "claude-code"}),
			line:   "claude-code: the server's",
		},
		"yours": {
			routes: listing(own("")),
			line:   "claude-code: yours at gateway.example.com since " + minute(givenAt),
		},
		"yours, refused": {
			routes: listing(own("REFUSED")),
			line: "claude-code: yours at gateway.example.com since " + minute(givenAt) + ", failing since " + minute(failedAt) +
				": refused by the provider (REFUSED): your work waits until they work again, or until you give them again, " +
				"or others, with remember credentials set claude-code",
		},
		"yours, out of reach": {
			routes: listing(own("UNREACHABLE")),
			line: "claude-code: yours at gateway.example.com since " + minute(givenAt) + ", failing since " + minute(failedAt) +
				": their API cannot be reached (UNREACHABLE): your work waits until they work again, or until you give them " +
				"again, or others, with remember credentials set claude-code",
		},
		"a server that fails to tell": {
			routes: api{"GET /v1/credentials": failing(http.StatusInternalServerError, "INTERNAL")},
			line:   "unknown: it failed",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			n := newNetwork(t, tt.routes)
			n.pairHome(t, home)

			r := run(t, []string{"status"})

			require.Equal(t, 0, r.code, r.errOut)
			assert.Equal(t, "server      "+n.url+"\n"+
				"paired      as laptop, for ada\n"+
				"answers     remember v0.3.0 (go1.27.1), api v1\n"+
				"credentials "+tt.line+"\n"+
				"queued      nothing\n", r.out)
		})
	}
}

func TestStatusJSONTellsWhoseCredentialsTheWorkOfThePersonRunsWith(t *testing.T) {
	tests := map[string]struct {
		routes      api
		credentials string
		problem     string
	}{
		"the server's": {routes: listing(&rememberv1.CredentialsStatus{Type: "claude-code"}), credentials: `{"claude-code":"server"}`},
		"yours":        {routes: listing(own("")), credentials: `{"claude-code":"own"}`},
		"yours refused": {
			routes:      listing(own("REFUSED")),
			credentials: `{"claude-code":"own"},"credentials_failure":{"claude-code":"REFUSED"}`, problem: "CREDENTIALS_REFUSED",
		},
		"yours out of reach": {
			routes:      listing(own("UNREACHABLE")),
			credentials: `{"claude-code":"own"},"credentials_failure":{"claude-code":"UNREACHABLE"}`, problem: "CREDENTIALS_FAILING",
		},
		"yours, a model their API does not know": {
			routes:      listing(own("MODEL_NOT_FOUND")),
			credentials: `{"claude-code":"own"},"credentials_failure":{"claude-code":"MODEL_NOT_FOUND"}`, problem: "CREDENTIALS_FAILING",
		},
		"a refusal before any other failure": {
			routes: listing(own("UNREACHABLE"), &rememberv1.CredentialsStatus{
				Type: "codex", Own: true, Since: timestamppb.New(givenAt), FailedAt: timestamppb.New(failedAt), Failure: "REFUSED",
			}, own("UNSEALABLE")),
			credentials: `{"claude-code":"own","codex":"own"},"credentials_failure":{"claude-code":"UNSEALABLE","codex":"REFUSED"}`,
			problem:     "CREDENTIALS_REFUSED",
		},
		"the server's, whatever it says of a failure": {
			routes:      listing(&rememberv1.CredentialsStatus{Type: "claude-code", Failure: "REFUSED"}),
			credentials: `{"claude-code":"server"}`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			n := newNetwork(t, tt.routes)
			n.pairHome(t, home)

			r := run(t, []string{"status", "--json"})

			require.Equal(t, 0, r.code, r.errOut)
			assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"server":"`+n.url+`","person":"ada","machine":"laptop",`+
				`"answers":true,"server_version":"v0.3.0","api":"v1","queued":0,"credentials":`+tt.credentials+
				`,"problem":"`+tt.problem+`"}`+"\n", r.out)
		})
	}
}

func TestStatusJSONLeavesOutTheCredentialsTheServerDoesNotTell(t *testing.T) {
	tests := map[string]api{
		"a server that fails to tell":         {"GET /v1/credentials": failing(http.StatusInternalServerError, "INTERNAL")},
		"a server older than the credentials": {},
		"a server that takes none":            listing(),
		"a server of another api": {
			versionRoute:          serving("v2"),
			"GET /v1/credentials": func(http.ResponseWriter, *http.Request) { t.Error("the credentials are asked") },
		},
	}
	for name, routes := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			n := newNetwork(t, routes)
			n.pairHome(t, home)

			r := run(t, []string{"status", "--json"})

			require.Equal(t, 0, r.code, r.errOut)
			var got map[string]any
			require.NoError(t, json.Unmarshal([]byte(r.out), &got))
			assert.NotContains(t, got, "credentials")
			assert.NotContains(t, got, "credentials_failure")
			assert.NotEqual(t, "CREDENTIALS_REFUSED", got["problem"])
			assert.NotEqual(t, "CREDENTIALS_FAILING", got["problem"])
		})
	}
}

func TestStatusJSONPrintsNoTypeOfAgentThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, listing(&rememberv1.CredentialsStatus{Type: "claude-code\x1b[2J"}))
	n.pairHome(t, home)

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"credentials":{"claude-code[2J":"server"}`)
}

func TestStatusJSONPrintsNoFailureThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, listing(own("UNREACHABLE\x1b[2J")))
	n.pairHome(t, home)

	r := run(t, []string{"status", "--json"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Contains(t, r.out, `"credentials_failure":{"claude-code":"UNREACHABLE[2J"}`)
	assert.Contains(t, r.out, `"problem":"CREDENTIALS_FAILING"`)
}

// silentServer listens on the loopback where a server would, answering nothing, and returns its
// address and a function that tells how many connections reached it so far.
func silentServer(t *testing.T) (string, func() int) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan net.Conn, 64)
	go func() {
		defer close(accepted)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	dialed := func() int {
		t.Helper()
		// The listener accepts the connections in the order they reached it: once it accepted one
		// of the test, it accepted every one made before.
		probe, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", ln.Addr().String())
		require.NoError(t, err)
		defer func() { _ = probe.Close() }()
		n := 0
		for {
			select {
			case conn, ok := <-accepted:
				require.True(t, ok, "the listener closed")
				_ = conn.Close()
				if conn.RemoteAddr().String() == probe.LocalAddr().String() {
					return n
				}
				n++
			case <-time.After(10 * time.Second):
				require.FailNow(t, "the listener did not accept the connection of the test")
			}
		}
	}
	return "https://" + ln.Addr().String(), dialed
}

// pairAt pairs the machine of home with the server at server, for person, as a join does: its key,
// then its pairing.
func pairAt(t *testing.T, home config.Home, server, person string) {
	t.Helper()
	_, err := machineKeys(home).PublicKey(t.Context())
	require.NoError(t, err)
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: server, Mode: config.NetworkMTLS, ServerKey: transport.FingerprintOf([]byte("the key of the server")),
		Machine: client.Machine{ID: uint64(laptop.ID), Name: "laptop"},
		Person:  client.Person{ID: uint64(laptop.PersonID), Name: person},
	}))
}

func TestStatusLocalTellsThePairingWithoutDialingTheServer(t *testing.T) {
	home := homes(t)
	server, dialed := silentServer(t)
	pairAt(t, home, server, "ada")
	queue := files.New(home.Queue(), 0, zerolog.Nop())
	for _, session := range []string{"session-1", "session-1", "session-2"} {
		require.NoError(t, queue.Append(t.Context(), session, []byte("a turn")))
	}

	asJSON := run(t, []string{"status", "--json", "--local"})
	lines := run(t, []string{"status", "--local"})

	require.Equal(t, 0, asJSON.code, asJSON.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":true,"server":"`+server+`","person":"ada","machine":"laptop",`+
		`"queued":3,"problem":""}`+"\n", asJSON.out)
	assert.Empty(t, asJSON.errOut)
	require.Equal(t, 0, lines.code, lines.errOut)
	assert.Equal(t, "server   "+server+"\n"+
		"paired   as laptop, for ada\n"+
		"queued   3 records of 2 sessions wait for the server\n", lines.out)
	assert.Empty(t, lines.errOut)
	assert.Zero(t, dialed(), "the server is never dialed")

	asked := run(t, []string{"status", "--json", "--timeout", "100ms"})

	assert.Contains(t, asked.out, `"answers":false,"queued":3,"problem":"UNREACHABLE"}`)
	assert.Positive(t, dialed(), "without --local, the server is dialed")
}

func TestStatusLocalLeavesOutWhatOnlyTheServerTells(t *testing.T) {
	tests := map[string]struct {
		routes api
		change func(t *testing.T, n *network)
	}{
		"a server that answers all":         {routes: listing(own("REFUSED"))},
		"a server that stopped":             {change: func(t *testing.T, n *network) { n.stop(t) }},
		"a server of another api":           {routes: api{versionRoute: serving("v2")}},
		"a server that no longer knows it":  {change: func(_ *testing.T, n *network) { n.paired.Store(nil) }},
		"a server whose credentials failed": {routes: listing(own("UNREACHABLE"))},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			n := newNetwork(t, tt.routes)
			n.pairHome(t, home)
			if tt.change != nil {
				tt.change(t, n)
			}

			r := run(t, []string{"status", "--json", "--local"})

			require.Equal(t, 0, r.code, r.errOut)
			var got map[string]any
			require.NoError(t, json.Unmarshal([]byte(r.out), &got))
			assert.Equal(t, []string{"machine", "paired", "person", "problem", "queued", "server", "version"}, slices.Sorted(maps.Keys(got)))
			assert.Empty(t, got["problem"])
		})
	}
}

func TestStatusLocalNamesWhatTheHomeAloneTells(t *testing.T) {
	tests := map[string]struct {
		change func(t *testing.T, home config.Home)
		status func(server string) string
	}{
		"no pairing": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Remove(filepath.Join(home.ClientDir(), client.PairingFile)))
			},
			status: func(string) string { return `"paired":false,"queued":0,"problem":"NOT_PAIRED"}` },
		},
		"a pairing it cannot read": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("not json"), 0o600))
			},
			status: func(string) string { return `"paired":false,"queued":0,"problem":"NOT_PAIRED"}` },
		},
		"a machine without its key": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Remove(filepath.Join(home.ClientDir(), file.KeyFile)))
			},
			status: func(server string) string {
				return `"paired":true,"server":"` + server + `","person":"ada","machine":"laptop","queued":0,"problem":"NOT_PAIRED"}`
			},
		},
		"a pairing in a mode it does not speak": {
			change: func(t *testing.T, home config.Home) {
				path := filepath.Join(home.ClientDir(), client.PairingFile)
				pairing := readJSON(t, path)
				pairing["mode"] = "cloudflare"
				data, err := json.Marshal(pairing)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(path, data, 0o600))
			},
			status: func(string) string { return `"paired":true,"queued":0,"problem":"INCOMPATIBLE"}` },
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			server, dialed := silentServer(t)
			pairAt(t, home, server, "ada")
			tt.change(t, home)

			r := run(t, []string{"status", "--json", "--local"})

			require.Equal(t, 0, r.code, r.errOut)
			assert.Equal(t, `{"version":"`+thisVersion()+`",`+tt.status(server)+"\n", r.out)
			assert.Zero(t, dialed(), "the server is never dialed")
		})
	}
}

func TestStatusLocalSaysAHomeWithoutAPairingAndMakesNothing(t *testing.T) {
	home := homes(t)

	asJSON := run(t, []string{"status", "--json", "--local"})
	lines := run(t, []string{"status", "--local"})

	require.Equal(t, 0, asJSON.code, asJSON.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"queued":0,"problem":"NOT_PAIRED"}`+"\n", asJSON.out)
	require.Equal(t, 0, lines.code, lines.errOut)
	assert.Equal(t, "server   this machine, over "+home.Socket()+"\n"+
		"paired   with no server: acting for the owner of this one\n"+
		"queued   nothing\n", lines.out, "the server of this machine is not asked")
	assert.NoDirExists(t, home.Dir)
}

func TestStatusLocalSaysAMachineLostItsKeyAndMakesNone(t *testing.T) {
	home := homes(t)
	server, dialed := silentServer(t)
	pairAt(t, home, server, "ada")
	key := filepath.Join(home.ClientDir(), file.KeyFile)
	require.NoError(t, os.Remove(key))

	asJSON := run(t, []string{"status", "--json", "--local"})
	lines := run(t, []string{"status", "--local"})

	require.Equal(t, 0, asJSON.code, asJSON.errOut)
	assert.Contains(t, asJSON.out, `"problem":"NOT_PAIRED"}`)
	require.Equal(t, 0, lines.code, lines.errOut)
	assert.Equal(t, "server   "+server+"\n"+
		"paired   as laptop, for ada\n"+
		"key      gone: join the server again with `remember join <code>`\n"+
		"queued   nothing\n", lines.out)
	assert.NoFileExists(t, key)
	assert.Zero(t, dialed(), "the server is never dialed")
}

func TestStatusLocalReadsTheHomeRememberHomeNames(t *testing.T) {
	server, dialed := silentServer(t)
	first := homes(t)
	pairAt(t, first, server, "ada")
	second := homes(t)
	pairAt(t, second, server, "grace")

	t.Setenv("REMEMBER_HOME", first.Dir)
	ada := run(t, []string{"status", "--json", "--local"})
	t.Setenv("REMEMBER_HOME", second.Dir)
	grace := run(t, []string{"status", "--json", "--local"})
	t.Setenv("REMEMBER_HOME", "relative")
	relative := run(t, []string{"status", "--json", "--local"})

	require.Equal(t, 0, ada.code, ada.errOut)
	assert.Contains(t, ada.out, `"person":"ada"`)
	require.Equal(t, 0, grace.code, grace.errOut)
	assert.Contains(t, grace.out, `"person":"grace"`)
	assert.Equal(t, cli.ExitMachine, relative.code)
	assert.Contains(t, relative.errOut, "INVALID_HOME")
	assert.Empty(t, relative.out)
	assert.Zero(t, dialed(), "the server is never dialed")
}

func TestStatusLocalFailsOnAHomeItCannotRead(t *testing.T) {
	tests := map[string]struct {
		change func(t *testing.T, home config.Home)
		args   []string
		code   string
	}{
		"a pairing others can write": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Chmod(filepath.Join(home.ClientDir(), client.PairingFile), 0o666)) //nolint:gosec // the test exposes it
			},
			args: []string{"status", "--json", "--local"},
			code: "PAIRING_EXPOSED",
		},
		"lines of a pairing others can write": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Chmod(filepath.Join(home.ClientDir(), client.PairingFile), 0o666)) //nolint:gosec // the test exposes it
			},
			args: []string{"status", "--local"},
			code: "PAIRING_EXPOSED",
		},
		"a key others can read": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Chmod(home.ClientDir(), 0o755)) //nolint:gosec // the test exposes it
			},
			args: []string{"status", "--json", "--local"},
			code: "KEY_EXPOSED",
		},
		"lines of a key others can read": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.Chmod(home.ClientDir(), 0o755)) //nolint:gosec // the test exposes it
			},
			args: []string{"status", "--local"},
			code: "KEY_EXPOSED",
		},
		"a key that is none": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), file.KeyFile), []byte("no key"), 0o600))
			},
			args: []string{"status", "--json", "--local"},
			code: "INVALID_KEY",
		},
		"lines of a key that is none": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), file.KeyFile), []byte("no key"), 0o600))
			},
			args: []string{"status", "--local"},
			code: "INVALID_KEY",
		},
		"queues it cannot read": {
			change: func(t *testing.T, home config.Home) {
				require.NoError(t, os.WriteFile(home.Queue(), []byte("no folder"), 0o600))
			},
			args: []string{"status", "--json", "--local"},
			code: "read the queues of the sessions: ",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			server, _ := silentServer(t)
			pairAt(t, home, server, "ada")
			tt.change(t, home)

			r := run(t, tt.args)

			assert.Equal(t, cli.ExitMachine, r.code)
			assert.Contains(t, r.errOut, tt.code)
			assert.Empty(t, r.out)
		})
	}
}

func TestStatusLocalRefusesATimeout(t *testing.T) {
	homes(t)
	for _, args := range [][]string{{"status", "--json", "--local", "--timeout", "3s"}, {"status", "--local", "--timeout", "1s"}} {
		r := run(t, args)

		assert.Equal(t, cli.ExitRefused, r.code, args)
		assert.Equal(t, "remember: status --local asks no server, and takes no --timeout\n", r.errOut, args)
		assert.Empty(t, r.out, args)
	}
}

func TestStatusLocalLeavesOutTheQueuesItDoesNotCountInTime(t *testing.T) {
	home := homes(t)
	require.NoError(t, files.New(home.Queue(), 0, zerolog.Nop()).Append(t.Context(), "session-1", []byte("a turn")))
	// The lock of the folder of the queues, which every reader of the queues waits for.
	lock, err := os.OpenFile(filepath.Join(home.Queue(), ".lock"), os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	require.NoError(t, syscall.Flock(int(lock.Fd()), syscall.LOCK_EX))

	start := time.Now()
	r := run(t, []string{"status", "--json", "--local"})
	elapsed := time.Since(start)

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, `{"version":"`+thisVersion()+`","paired":false,"problem":"NOT_PAIRED"}`+"\n", r.out)
	assert.Less(t, elapsed, hostDefault, "it counts within a bound of its own, shorter than the deadline of --json")
}
