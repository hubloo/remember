package machine_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// answering answers a search with found, and keeps what it was asked.
func answering(asked *rememberv1.SearchRequest, found *rememberv1.SearchResponse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readMessage(r, asked); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		writeMessage(w, r, http.StatusOK, found)
	}
}

func TestSearchPrintsTheLinesOfTheToolInTheProjectOfTheWorkingFolder(t *testing.T) {
	home := homes(t)
	inProject(t)
	asked := &rememberv1.SearchRequest{}
	serveSocket(t, home, api{"POST /v1/search": searching(asked)})

	r := run(t, []string{"search", "runtime", "tests"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "#1204 (fact · go · 2026-11-30) The tests of the runtime run with -short on a laptop\n", r.out)
	assert.Equal(t, "runtime tests", asked.GetQuery())
	assert.Equal(t, golang.Key, asked.GetProject().GetKey())
	assert.Equal(t, rememberv1.SearchScope_SEARCH_SCOPE_CURRENT, asked.GetScope())
}

func TestSearchReachesTheServerTheMachineIsPairedWith(t *testing.T) {
	home := homes(t)
	inProject(t)
	asked := &rememberv1.SearchRequest{}
	newNetwork(t, api{"POST /v1/search": searching(asked)}).pairHome(t, home)

	r := run(t, []string{"search", "runtime tests"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "#1204 (fact · go · 2026-11-30) The tests of the runtime run with -short on a laptop\n", r.out)
}

func TestSearchLooksInTheProjectItIsGiven(t *testing.T) {
	for flag, want := range map[string]*rememberv1.SearchRequest{
		"all": {Scope: rememberv1.SearchScope_SEARCH_SCOPE_ALL},
		"ALL": {Scope: rememberv1.SearchScope_SEARCH_SCOPE_ALL},
		"net": {Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: "net"},
	} {
		home := homes(t)
		inProject(t)
		asked := &rememberv1.SearchRequest{}
		serveSocket(t, home, api{"POST /v1/search": searching(asked)})

		r := run(t, []string{"search", "runtime tests", "--project", flag})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want.GetScope(), asked.GetScope(), flag)
		assert.Equal(t, want.GetProjectName(), asked.GetProjectName(), flag)
	}
}

func TestSearchSaysWhenNothingIsFound(t *testing.T) {
	for flag, want := range map[string]string{
		"":    `nothing found in this project; try other words, or project "all"`,
		"all": "nothing found in any project; try other words",
	} {
		home := homes(t)
		inProject(t)
		serveSocket(t, home, api{"POST /v1/search": answering(&rememberv1.SearchRequest{}, &rememberv1.SearchResponse{})})

		r := run(t, []string{"search", "runtime tests", "--project", flag})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want+"\n", r.out, flag)
	}
}

func TestSearchNamesTheProjectsTheMemoryKnows(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{
		"POST /v1/search": answering(&rememberv1.SearchRequest{}, &rememberv1.SearchResponse{UnknownProject: true}),
		"GET /v1/projects": func(w http.ResponseWriter, r *http.Request) {
			writeMessage(w, r, http.StatusOK, &rememberv1.ListProjectsResponse{Projects: []*rememberv1.ProjectRef{
				{Key: golang.Key, Name: "go"}, {Key: "github.com/golang/tools", Name: "tools"},
			}})
		},
	})

	r := run(t, []string{"search", "runtime tests", "--project", "nope"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: UNKNOWN_PROJECT: no project named \"nope\"; the projects the memory knows: go, tools\n", r.errOut)
	assert.Empty(t, r.out)
}

func TestSearchNamesAProjectEvenWhenTheMemoryCannotListThem(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{
		"POST /v1/search": answering(&rememberv1.SearchRequest{}, &rememberv1.SearchResponse{UnknownProject: true}),
		"GET /v1/projects": func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "the index is broken")
		},
	})

	r := run(t, []string{"search", "runtime tests", "--project", "nope"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: UNKNOWN_PROJECT: no project named \"nope\"\n", r.errOut)
}

func TestSearchRefusesAnEmptyQuery(t *testing.T) {
	homes(t)

	r := run(t, []string{"search", " "})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: give a query: the words to look for\n", r.errOut)
}

func TestSearchSaysWhenTheServerIsUnreachable(t *testing.T) {
	homes(t)
	inProject(t)

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: the server of this machine is unreachable: "+
		"pair this machine with a server with `remember join <code>`, or start the server of this machine: ")
	assert.Contains(t, r.errOut, "UNREACHABLE")
	assert.Contains(t, r.errOut, "; nothing was read\n")
}

func TestSearchSaysWhenThePairedServerIsUnreachable(t *testing.T) {
	home := homes(t)
	inProject(t)
	n := newNetwork(t, api{})
	n.pairHome(t, home)
	n.stop(t)

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "remember: the server at "+n.url+" is unreachable, check the network and that the server runs: ")
}

func TestSearchReportsAFailureOfTheServer(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{"POST /v1/search": func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "the index is broken")
	}})

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitFailed, r.code)
	assert.Equal(t, "remember: POST /v1/search: INTERNAL (500): the index is broken; nothing was read\n", r.errOut)
}

func TestSearchNeedsTheProjectOfTheWorkingFolder(t *testing.T) {
	homes(t)
	t.Setenv("HOME", "")

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "find the home folder")
}

func TestSearchNeedsAHome(t *testing.T) {
	homes(t)
	t.Setenv("REMEMBER_HOME", "relative")

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "INVALID_HOME")
}

func TestSearchNeedsAPairingItCanRead(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	r := run(t, []string{"search", "runtime tests"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "PAIRING_EXPOSED")
}

func TestSearchPrintsNothingThatDrivesTheTerminal(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{
		"POST /v1/search": answering(&rememberv1.SearchRequest{}, &rememberv1.SearchResponse{UnknownProject: true}),
		"GET /v1/projects": func(w http.ResponseWriter, r *http.Request) {
			writeMessage(w, r, http.StatusOK, &rememberv1.ListProjectsResponse{Projects: []*rememberv1.ProjectRef{
				{Key: golang.Key, Name: "go\x1b]52;c;cm0gLXJmIH4=\x07"}, {Key: "github.com/golang/tools", Name: "\x1b[2Jtools"},
			}})
		},
	})

	r := run(t, []string{"search", "runtime tests", "--project", "nope"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: UNKNOWN_PROJECT: no project named \"nope\"; the projects the memory knows: [2Jtools, go]52;c;cm0gLXJmIH4=\n", r.errOut)
}
