package machine_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// The dates the server of the tests answers for credentials.
var (
	givenAt  = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	failedAt = time.Date(2026, 12, 6, 8, 15, 0, 0, time.UTC)
)

// minute is t as the commands print it, to the minute in the time zone of the machine, whatever
// the zone of the machine that runs the tests.
func minute(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04")
}

// exampleKey is the key the tests give, which no output ever holds.
const exampleKey = "sk-example"

// credentialsServer answers the routes of the credentials, and keeps what it was asked.
type credentialsServer struct {
	mu sync.Mutex
	// asked is the method and the path of each request.
	asked []string
	set   *rememberv1.SetCredentialsRequest
	// changed is what a set and a remove answer.
	changed bool
	// listed is what the list answers.
	listed []*rememberv1.CredentialsStatus
}

func (s *credentialsServer) routes() api {
	return api{
		"GET /v1/credentials": func(w http.ResponseWriter, r *http.Request) {
			s.keep(r)
			writeMessage(w, r, http.StatusOK, &rememberv1.ListCredentialsResponse{Credentials: s.listed})
		},
		"PUT /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
			s.keep(r)
			req := &rememberv1.SetCredentialsRequest{}
			if err := readMessage(r, req); err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the body holds no SetCredentialsRequest")
				return
			}
			s.mu.Lock()
			s.set = req
			s.mu.Unlock()
			writeMessage(w, r, http.StatusOK, &rememberv1.SetCredentialsResponse{Changed: s.changed})
		},
		"DELETE /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
			s.keep(r)
			writeMessage(w, r, http.StatusOK, &rememberv1.RemoveCredentialsResponse{Changed: s.changed})
		},
	}
}

func (s *credentialsServer) keep(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r.Method+" "+r.URL.EscapedPath())
}

// requests returns the method and the path of each request the server was asked, in turn.
func (s *credentialsServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// given returns the credentials the last set gave.
func (s *credentialsServer) given() *rememberv1.SetCredentialsRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set
}

// assertNoKey asserts that nothing r printed holds the key.
func assertNoKey(t *testing.T, r result) {
	t.Helper()
	assert.NotContains(t, r.out, exampleKey)
	assert.NotContains(t, r.errOut, exampleKey)
}

func TestCredentialsListWhoseCredentialsTheWorkRunsWith(t *testing.T) {
	for name, tc := range map[string]struct {
		status *rememberv1.CredentialsStatus
		want   string
	}{
		"yours": {
			status: &rememberv1.CredentialsStatus{Type: "claude-code", Own: true, Since: timestamppb.New(givenAt)},
			want:   "claude-code  yours since " + minute(givenAt) + "\n",
		},
		"yours at a gateway": {
			status: &rememberv1.CredentialsStatus{
				Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), BaseUrlHost: "gateway.example.com",
			},
			want: "claude-code  yours at gateway.example.com since " + minute(givenAt) + "\n",
		},
		"the server's": {
			status: &rememberv1.CredentialsStatus{Type: "claude-code"},
			want:   "claude-code  the server's\n",
		},
		"refused": {
			status: &rememberv1.CredentialsStatus{
				Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), FailedAt: timestamppb.New(failedAt), Failure: "REFUSED",
			},
			want: "claude-code  yours since " + minute(givenAt) + ", failing since " + minute(failedAt) +
				": refused by the provider (REFUSED)\n",
		},
		"out of reach": {
			status: &rememberv1.CredentialsStatus{
				Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), FailedAt: timestamppb.New(failedAt),
				Failure: "UNREACHABLE", BaseUrlHost: "gateway.example.com",
			},
			want: "claude-code  yours at gateway.example.com since " + minute(givenAt) + ", failing since " + minute(failedAt) +
				": their API cannot be reached (UNREACHABLE)\n",
		},
		"no answer in time": {
			status: &rememberv1.CredentialsStatus{
				Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), FailedAt: timestamppb.New(failedAt),
				Failure: "TIMEOUT", BaseUrlHost: "gateway.example.com",
			},
			want: "claude-code  yours at gateway.example.com since " + minute(givenAt) + ", failing since " + minute(failedAt) +
				": their API gave no answer in time (TIMEOUT)\n",
		},
		"no longer open, before a call met them": {
			status: &rememberv1.CredentialsStatus{Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), Failure: "UNSEALABLE"},
			want: "claude-code  yours since " + minute(givenAt) +
				", failing: they no longer open under the key of the server (UNSEALABLE)\n",
		},
		"a failure of a newer server": {
			status: &rememberv1.CredentialsStatus{
				Type: "claude-code", Own: true, Since: timestamppb.New(givenAt), FailedAt: timestamppb.New(failedAt),
				Failure: "SOMETHING_NEW\x1b[2J",
			},
			want: "claude-code  yours since " + minute(givenAt) + ", failing since " + minute(failedAt) + ": SOMETHING_NEW?[2J\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			s := &credentialsServer{listed: []*rememberv1.CredentialsStatus{tc.status}}
			serveSocket(t, home, s.routes())

			r := run(t, []string{"credentials"})

			require.Equal(t, 0, r.code, r.errOut)
			assert.Equal(t, tc.want, r.out)
			assert.Empty(t, r.errOut)
			assert.Equal(t, []string{"GET /v1/credentials"}, s.requests())
		})
	}
}

func TestCredentialsListAlignsTheTypesTheServerAnswers(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{listed: []*rememberv1.CredentialsStatus{
		{Type: "claude-code", Own: true, Since: timestamppb.New(givenAt)},
		{Type: "agent\x1b[2J"},
	}}
	newNetwork(t, s.routes()).pairHome(t, home)

	r := run(t, []string{"credentials"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "claude-code  yours since "+minute(givenAt)+"\n"+
		"agent?[2J    the server's\n", r.out)
}

func TestCredentialsListSaysWhenTheServerTakesNone(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, (&credentialsServer{}).routes())

	r := run(t, []string{"credentials"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "None: the server of this machine takes credentials of no agent.\n", r.out)
}

func TestCredentialsSetGivesTheKeyOfTheInputAndTheBaseURL(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())

	r := runWith(t, strings.NewReader("  "+exampleKey+"\n"), []string{"credentials", "set", "claude-code", "--base-url", "https://gateway.example.com"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "The credentials of claude-code are kept by the server of this machine: "+
		"the calls of a model it makes for your work run with them from now on.\n", r.out)
	assert.Empty(t, r.errOut)
	assert.Equal(t, []string{"PUT /v1/credentials/claude-code"}, s.requests())
	given := s.given()
	assert.Equal(t, "claude-code", given.GetType())
	assert.Equal(t, exampleKey, given.GetKey())
	assert.Equal(t, "https://gateway.example.com", given.GetBaseUrl())
	assertNoKey(t, r)
}

func TestCredentialsSetSaysWhenThePairedServerKeepsThemAlready(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{}
	n := newNetwork(t, s.routes())
	n.pairHome(t, home)

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "The credentials of claude-code are already those kept by the server at "+n.url+": nothing changed.\n", r.out)
	assert.Empty(t, s.given().GetBaseUrl())
	assertNoKey(t, r)
}

func TestCredentialsSetPrintsWhetherTheyChangedInJSON(t *testing.T) {
	for changed, want := range map[bool]string{true: "{\"changed\": true}\n", false: "{\"changed\": false}\n"} {
		home := homes(t)
		serveSocket(t, home, (&credentialsServer{changed: changed}).routes())

		r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code", "--json"})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want, r.out)
		assert.True(t, json.Valid([]byte(r.out)))
		assert.Empty(t, r.errOut)
	}
}

func TestCredentialsSetRefusesAnInputWithoutAKey(t *testing.T) {
	for _, input := range []string{"", " \n\t"} {
		home := homes(t)
		s := &credentialsServer{changed: true}
		serveSocket(t, home, s.routes())

		r := runWith(t, strings.NewReader(input), []string{"credentials", "set", "claude-code"})

		assert.Equal(t, cli.ExitRefused, r.code)
		assert.Equal(t, "remember: EMPTY_KEY: no key on the input; give it there, never as an argument: "+
			"printf %s \"$ANTHROPIC_API_KEY\" | remember credentials set claude-code\n", r.errOut)
		assert.Empty(t, r.out)
		assert.Empty(t, s.requests())
	}
}

func TestCredentialsSetRefusesAnInputThatIsNoKey(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())

	r := runWith(t, strings.NewReader(exampleKey+" "+exampleKey), []string{"credentials", "set", "claude-code"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "INVALID_KEY")
	assert.Empty(t, s.requests())
	assertNoKey(t, r)
}

func TestCredentialsSetSaysWhenTheInputCannotBeRead(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())

	r := runWith(t, iotest.ErrReader(errors.New("broken pipe")), []string{"credentials", "set", "claude-code"})

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Equal(t, "remember: read the key: broken pipe\n", r.errOut)
	assert.Empty(t, s.requests())
}

func TestCredentialsSetRefusesAnEmptyType(t *testing.T) {
	homes(t)

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", " "})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: give the type of the agent the credentials are for, such as claude-code\n", r.errOut)
}

func TestCredentialsSetReadsOneHiddenLineFromATerminal(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())
	d := deps(t)
	var line []byte
	d.Terminal = func(io.Reader) (int, bool) { return 7, true }
	d.ReadHidden = func(fd int) ([]byte, error) {
		if fd != 7 {
			return nil, errors.New("not the terminal")
		}
		line = []byte(" " + exampleKey + " ")
		return line, nil
	}

	r := runDeps(t, strings.NewReader("sk-of-the-pipe"), []string{"credentials", "set", "claude-code"}, d)

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "The key of claude-code (hidden): \n", r.errOut)
	assert.Contains(t, r.out, "The credentials of claude-code are kept by the server of this machine")
	assert.Equal(t, exampleKey, s.given().GetKey())
	assert.Equal(t, make([]byte, len(line)), line, "the line read is cleared")
	assertNoKey(t, r)
}

func TestCredentialsSetSaysWhenTheTerminalCannotBeRead(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())
	d := deps(t)
	d.Terminal = func(io.Reader) (int, bool) { return 7, true }
	d.ReadHidden = func(int) ([]byte, error) { return nil, errors.New("not a tty") }

	r := runDeps(t, nil, []string{"credentials", "set", "claude-code"}, d)

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Contains(t, r.errOut, "remember: read the key on the terminal: not a tty\n")
	assert.Empty(t, s.requests())
}

func TestCredentialsSetRefusesAnEmptyLineFromATerminal(t *testing.T) {
	home := homes(t)
	s := &credentialsServer{changed: true}
	serveSocket(t, home, s.routes())
	d := deps(t)
	d.Terminal = func(io.Reader) (int, bool) { return 7, true }
	d.ReadHidden = func(int) ([]byte, error) { return []byte("  "), nil }

	r := runDeps(t, nil, []string{"credentials", "set", "claude-code"}, d)

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "remember: EMPTY_KEY: no key on the input")
	assert.Empty(t, s.requests())
}

func TestCredentialsSetSaysWhatTheServerRefuses(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{"PUT /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the base URL would carry the key in clear")
	}})

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code", "--base-url", "http://gateway.example.com"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: PUT /v1/credentials/{type}: INVALID_ARGUMENT (400): the base URL would carry the key in clear\n", r.errOut)
	assert.Empty(t, r.out)
	assertNoKey(t, r)
}

func TestCredentialsSetRefusesABaseURLTheServerRefuses(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{"PUT /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusBadRequest, "BASE_URL_REFUSED", "a base URL whose host is an address of the networks of the server")
	}})

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code", "--base-url", "https://10.0.0.5"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: PUT /v1/credentials/{type}: BASE_URL_REFUSED (400): "+
		"a base URL whose host is an address of the networks of the server\n", r.errOut)
	assertNoKey(t, r)
}

func TestCredentialsSetRefusesABaseURLWhoseHostDoesNotResolve(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{"PUT /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusBadRequest, "BASE_URL_UNRESOLVED", "a base URL whose host the server cannot resolve")
	}})

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code", "--base-url", "https://nowhere.example.com"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: PUT /v1/credentials/{type}: BASE_URL_UNRESOLVED (400): "+
		"a base URL whose host the server cannot resolve\n", r.errOut)
	assertNoKey(t, r)
}

func TestCredentialsExitFourWhenTheServerIsUnreachable(t *testing.T) {
	for _, args := range [][]string{
		{"credentials"},
		{"credentials", "set", "claude-code"},
		{"credentials", "remove", "claude-code"},
	} {
		homes(t)

		r := runWith(t, strings.NewReader(exampleKey), args)

		assert.Equal(t, cli.ExitMachine, r.code, args)
		assert.Contains(t, r.errOut, "remember: the server of this machine is unreachable: ", args)
		assert.Empty(t, r.out, args)
		assertNoKey(t, r)
	}
}

func TestCredentialsSayWhenThePairedServerIsUnreachable(t *testing.T) {
	home := homes(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)
	n.stop(t)

	r := runWith(t, strings.NewReader(exampleKey), []string{"credentials", "set", "claude-code"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: the server at "+n.url+" is unreachable, check the network and that the server runs: ")
	assertNoKey(t, r)
}

func TestCredentialsSayWhenTheServerKnowsThemNot(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{})

	r := run(t, []string{"credentials"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Contains(t, r.errOut, "remember: the server of this machine takes no credentials: it runs an older remember, update it: "+
		"GET /v1/credentials: NOT_FOUND (404)")
}

func TestCredentialsNeedAHome(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	for _, args := range [][]string{
		{"credentials"},
		{"credentials", "set", "claude-code"},
		{"credentials", "remove", "claude-code"},
	} {
		r := runWith(t, strings.NewReader(exampleKey), args)

		assert.Equal(t, cli.ExitMachine, r.code, args)
		assert.Contains(t, r.errOut, "INVALID_HOME", args)
	}
}

func TestCredentialsNeedAPairingTheyCanRead(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	r := run(t, []string{"credentials", "remove", "claude-code"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "PAIRING_EXPOSED")
}

func TestCredentialsRemoveSaysWhetherAnyWereKept(t *testing.T) {
	for changed, want := range map[bool]string{
		true: "The credentials of claude-code are forgotten by the server of this machine: " +
			"the calls of a model it makes for your work run with its own again.\n",
		false: "No credentials of claude-code were kept by the server of this machine: nothing changed.\n",
	} {
		home := homes(t)
		s := &credentialsServer{changed: changed}
		serveSocket(t, home, s.routes())

		r := run(t, []string{"credentials", "remove", "claude-code"})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want, r.out)
		assert.Equal(t, []string{"DELETE /v1/credentials/claude-code"}, s.requests())
	}
}

func TestCredentialsRemovePrintsWhetherTheyChangedInJSON(t *testing.T) {
	for changed, want := range map[bool]string{true: "{\"changed\": true}\n", false: "{\"changed\": false}\n"} {
		home := homes(t)
		serveSocket(t, home, (&credentialsServer{changed: changed}).routes())

		r := run(t, []string{"credentials", "remove", "claude-code", "--json"})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want, r.out)
		assert.Empty(t, r.errOut)
	}
}

func TestCredentialsRemoveRefusesAnEmptyType(t *testing.T) {
	homes(t)

	r := run(t, []string{"credentials", "remove", ""})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: give the type of the agent the credentials are for, such as claude-code\n", r.errOut)
}

func TestCredentialsSaysWhatTheServerRefusesOfARemove(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{"DELETE /v1/credentials/{type}": func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the server takes no credentials of this type")
	}})

	r := run(t, []string{"credentials", "remove", "other"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: DELETE /v1/credentials/{type}: INVALID_ARGUMENT (400): the server takes no credentials of this type\n", r.errOut)
	assert.Empty(t, r.out)
}
