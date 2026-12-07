package app_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	clientmocks "github.com/hubloo/remember/internal/client/mocks"
	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// administering is the system of the commands of the administration, which call the server of the
// home of the test over its socket.
func administering() app.System {
	return app.System{Admin: func(home config.Home) (client.Admin, error) { return client.NewAdmin(home) }}
}

// administeringWith is the system of the commands of the administration, which call admin.
func administeringWith(admin client.Admin) app.System {
	return app.System{Admin: func(config.Home) (client.Admin, error) { return admin, nil }}
}

// paired starts a server on the home of the test that pairs machines in mtls.
func paired(t *testing.T) {
	t.Helper()
	cfg := serverConfig(t)
	cfg.Network = config.Network{Mode: config.NetworkMTLS, Address: "127.0.0.1:0", PublicURL: "https://memory.example.com:7444"}
	started(t, cfg)
}

func TestPairPrintsTheCodeOfAnotherMachineOnce(t *testing.T) {
	home(t)
	paired(t)

	code, stdout, stderr := run(t.Context(), administering(), nil, "pair")

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "To pair another machine of yours")
	assert.Contains(t, stdout, "  remember join remember1:")
	assert.Equal(t, 1, strings.Count(stdout, "remember1:"), "the code is printed once")
}

func TestPairMakesThePersonItNames(t *testing.T) {
	home(t)
	paired(t)

	code, stdout, stderr := run(t.Context(), administering(), nil, "pair", "alice")
	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "To pair a machine of alice")

	code, stdout, stderr = run(t.Context(), administering(), nil, "users")
	require.Equal(t, 0, code, stderr)
	assert.Regexp(t, `(?m)^alice\s+-\s+-\s+-\s+-$`, stdout)
}

func TestPairIsRefusedWhileTheNetworkIsOff(t *testing.T) {
	home(t)
	started(t, serverConfig(t))

	code, stdout, stderr := run(t.Context(), administering(), nil, "pair")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "make a pairing code: the network of the server is off (NETWORK_OFF); "+
		"install it with `remember install --network mtls --public-url <url>`")
	assert.Equal(t, 1, strings.Count(stderr, "the network of the server is off"), "the sentence of the server is said once")
	assert.NotContains(t, stderr, "/v1/admin", "nor the route")
	assert.NotContains(t, stderr, "409", "nor the status")
}

func TestPairIsRefusedWithoutThePublicURL(t *testing.T) {
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().CreatePairing(mock.Anything, mock.Anything).Return(nil, &client.Error{Status: 409, Code: "PUBLIC_URL_MISSING"})
	home(t)

	code, _, stderr := run(t.Context(), administeringWith(admin), nil, "pair")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "make a pairing code: PUBLIC_URL_MISSING; install the server again with the URL")
}

func TestPairRefusesANameTheServerRefuses(t *testing.T) {
	home(t)
	paired(t)

	code, _, stderr := run(t.Context(), administering(), nil, "pair", "not a name")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_ARGUMENT")
}

// minute is a time as users writes it, to the minute.
const minute = `\d{4}-\d\d-\d\d \d\d:\d\d`

// serverLine reads the line of the machine of the server in what users writes, whose last group is
// when the machine was last seen.
func serverLine(t *testing.T) *regexp.Regexp {
	t.Helper()
	return regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(serverOwner.Name) + `\s+` + regexp.QuoteMeta(serverOwner.Machine) +
		` \(the server\)\s+1\s+` + minute +
		`\s+(never|` + minute + `)$`)
}

func TestUsersListsTheOwnerAndTheMachineOfTheServer(t *testing.T) {
	home(t)
	started(t, serverConfig(t))

	code, stdout, stderr := run(t.Context(), administering(), nil, "users")

	require.Equal(t, 0, code, stderr)
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	require.Len(t, lines, 2, stdout)
	assert.Regexp(t, `^PERSON\s+MACHINE\s+ID\s+JOINED\s+LAST SEEN$`, lines[0])
	// The request of users itself is recorded in the background: it may not be written yet.
	assert.Regexp(t, serverLine(t), lines[1])
}

func TestUsersShowsTheMachineOfTheServerSeenAtTheRequestsOfItsSocket(t *testing.T) {
	h := home(t)
	before := time.Now().Truncate(time.Minute)
	started(t, serverConfig(t))
	assert.Contains(t, get(t, h), `"api_versions"`)
	server := serverLine(t)

	var seen string
	require.Eventually(t, func() bool {
		code, stdout, _ := run(t.Context(), administering(), nil, "users")
		match := server.FindStringSubmatch(stdout)
		if code != 0 || match == nil || match[1] == "never" {
			return false
		}
		seen = match[1]
		return true
	}, 30*time.Second, 10*time.Millisecond)

	at, err := time.ParseInLocation("2006-01-02 15:04", seen, time.Local)
	require.NoError(t, err)
	assert.False(t, at.Before(before), "seen at %s, before the server started at %s", at, before)
	assert.False(t, at.After(time.Now()), "seen at %s, after now", at)
}

func TestUsersShowsWhenAMachineWasLastSeen(t *testing.T) {
	seen := time.Date(2026, 12, 5, 9, 30, 0, 0, time.Local)
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().ListPeople(mock.Anything, mock.Anything).Return(&rememberv1.ListPeopleResponse{People: []*rememberv1.AdminPerson{{
		Person:   &rememberv1.Person{Id: 2, Name: "alice"},
		Machines: []*rememberv1.Machine{{Id: 7, Name: "laptop", KeyId: "k", JoinedAt: timestamppb.New(seen), LastSeenAt: timestamppb.New(seen)}},
	}}}, nil)
	home(t)

	code, stdout, stderr := run(t.Context(), administeringWith(admin), nil, "users")

	require.Equal(t, 0, code, stderr)
	assert.Regexp(t, `(?m)^alice\s+laptop\s+7\s+2026-12-05 09:30\s+2026-12-05 09:30$`, stdout)
}

func TestUsersRemovesAMachine(t *testing.T) {
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().RemoveMachine(mock.Anything, mock.MatchedBy(func(req *rememberv1.RemoveMachineRequest) bool {
		return req.GetMachineId() == 7
	})).Return(&rememberv1.RemoveMachineResponse{}, nil)
	home(t)

	code, stdout, stderr := run(t.Context(), administeringWith(admin), nil, "users", "--remove-machine", "7")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "The machine 7 is removed: the server refuses its requests from now on.\n", stdout)
}

func TestUsersRefusesToRemoveAMachineTheServerDoesNotKnow(t *testing.T) {
	home(t)
	started(t, serverConfig(t))

	code, _, stderr := run(t.Context(), administering(), nil, "users", "--remove-machine", "99")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "NOT_FOUND")
}

func TestUsersRefusesToRemoveTheMachineOfTheServer(t *testing.T) {
	home(t)
	started(t, serverConfig(t))

	code, _, stderr := run(t.Context(), administering(), nil, "users", "--remove-machine", "1")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_ARGUMENT")
}

func TestTheAdministrationSaysWhenTheServerDoesNotRun(t *testing.T) {
	home(t)

	code, _, stderr := run(t.Context(), administering(), nil, "users")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "list the people: the server does not answer on its socket (UNREACHABLE); "+
		"is it running? `remember doctor` tells")
}

func TestTheAdministrationFailsWhatTheServerFails(t *testing.T) {
	admin := clientmocks.NewAdmin(t)
	admin.EXPECT().ListPeople(mock.Anything, mock.Anything).Return(nil, &client.Error{Status: 500, Code: "INTERNAL", Message: "the server failed"})
	home(t)

	code, _, stderr := run(t.Context(), administeringWith(admin), nil, "users")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "list the people: the server failed (INTERNAL)")
}

func TestTheAdministrationRefusesAHomeItCannotUse(t *testing.T) {
	home(t)
	t.Setenv("REMEMBER_HOME", "relative")

	for _, args := range [][]string{{"pair"}, {"users"}, {"restore", "records.jsonl"}} {
		code, _, _ := run(t.Context(), administering(), nil, args...)

		assert.Equal(t, cli.ExitRefused, code, args)
	}
}

func TestTheAdministrationRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	home := longHome(t)

	for _, args := range [][]string{{"pair"}, {"users"}, {"restore", "records.jsonl"}} {
		code, _, stderr := run(t.Context(), administering(), nil, args...)

		assert.Equal(t, cli.ExitRefused, code, args)
		assert.Contains(t, stderr, "INVALID_HOME", args)
	}
	assert.NoDirExists(t, home.Dir, "nothing is made")
}
