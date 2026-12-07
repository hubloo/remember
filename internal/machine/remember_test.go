package machine_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// remembering answers a remember with done, and keeps what it was asked.
func remembering(asked *rememberv1.RememberRequest, done *rememberv1.RememberResponse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readMessage(r, asked); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		writeMessage(w, r, http.StatusOK, done)
	}
}

// failing answers every request with the Error of code and status.
func failing(status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, status, code, "it failed")
	}
}

func TestRememberWritesAFactInTheProjectOfTheWorkingFolder(t *testing.T) {
	home := homes(t)
	inProject(t)
	asked := &rememberv1.RememberRequest{}
	serveSocket(t, home, api{"POST /v1/remember": remembering(asked, &rememberv1.RememberResponse{
		Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_NEW, Id: 95001,
	})})

	r := run(t, []string{"remember", "In this project,", "the tests of the runtime run with -short", "--why", " a full run takes an hour "})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "new #95001\n", r.out)
	assert.Equal(t, "In this project, the tests of the runtime run with -short", asked.GetStatement())
	assert.Equal(t, "a full run takes an hour", asked.GetWhy())
	assert.Equal(t, golang.Key, asked.GetProject().GetKey())
	assert.Zero(t, asked.GetReplaces())
}

func TestRememberSaysWhatTheMemoryDid(t *testing.T) {
	for want, done := range map[string]*rememberv1.RememberResponse{
		"new #95002, replaces #12": {Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED, Id: 95002, ReplacedId: 12},
		"already known as #1204":   {Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN, Id: 1204},
	} {
		home := homes(t)
		inProject(t)
		asked := &rememberv1.RememberRequest{}
		serveSocket(t, home, api{"POST /v1/remember": remembering(asked, done)})

		r := run(t, []string{"remember", "The tests run with -short", "--why", "a full run takes an hour", "--replaces", "#12"})

		require.Equal(t, 0, r.code, r.errOut)
		assert.Equal(t, want+"\n", r.out)
		assert.Equal(t, uint64(12), asked.GetReplaces())
	}
}

func TestRememberRefusesToReplaceWhatTheMemoryDoesNotHold(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{"POST /v1/remember": failing(http.StatusNotFound, "NOT_FOUND")})

	r := run(t, []string{"remember", "The tests run with -short", "--why", "a full run takes an hour", "--replaces", "12"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: #12 is not in the memory; nothing was written\n", r.errOut)
}

func TestRememberRefusesToReplaceWhatIsNotAFact(t *testing.T) {
	home := homes(t)
	inProject(t)
	serveSocket(t, home, api{"POST /v1/remember": func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusNotFound, &rememberv1.Error{Code: "NOT_FOUND", Message: "it failed", Kind: rememberv1.Kind_KIND_THREAD})
	}})

	r := run(t, []string{"remember", "The tests run with -short", "--why", "a full run takes an hour", "--replaces", "#46"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: #46 is a thread, not a fact: only a fact can be replaced, and nothing was written. "+
		"Remember the statement without replaces; a thread closes on its own at the end of a later session that finishes it\n", r.errOut)
}

func TestRememberRefusesAFactWithoutWhatItNeeds(t *testing.T) {
	homes(t)
	for want, args := range map[string][]string{
		"remember: give a statement and why to remember it\n":                 {"remember", " ", "--why", "a full run takes an hour"},
		"remember: give why the statement is worth remembering, with --why\n": {"remember", "The tests run with -short"},
		"remember: --replaces is no id: an id is a number from 1, such as 1204 or #1204\n": {
			"remember", "The tests run with -short", "--why", "a full run takes an hour", "--replaces", "twelve",
		},
	} {
		r := run(t, args)

		assert.Equal(t, cli.ExitRefused, r.code, want)
		assert.Equal(t, want, r.errOut)
	}
}

func TestRememberSaysWhatAFailureMeansForTheFact(t *testing.T) {
	home := homes(t)
	inProject(t)
	args := []string{"remember", "The tests run with -short", "--why", "a full run takes an hour"}

	unreachable := run(t, args)

	assert.Equal(t, cli.ExitMachine, unreachable.code)
	assert.Contains(t, unreachable.errOut, "the server of this machine is unreachable")
	assert.Contains(t, unreachable.errOut, "; nothing was written\n")

	serveSocket(t, home, api{"POST /v1/remember": failing(http.StatusInternalServerError, "INTERNAL")})

	failed := run(t, args)

	assert.Equal(t, cli.ExitFailed, failed.code)
	assert.Equal(t, "remember: POST /v1/remember: INTERNAL (500): it failed; it may be written or not: remembering it again is safe\n", failed.errOut)
}

func TestRememberNeedsTheProjectOfTheWorkingFolder(t *testing.T) {
	homes(t)
	t.Setenv("HOME", "")

	r := run(t, []string{"remember", "The tests run with -short", "--why", "a full run takes an hour"})

	assert.Equal(t, cli.ExitMachine, r.code)
	assert.Contains(t, r.errOut, "find the home folder")
}

func TestRememberNeedsAHomeAndAPairing(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)
	args := []string{"remember", "The tests run with -short", "--why", "a full run takes an hour"}

	exposed := run(t, args)

	assert.Equal(t, cli.ExitMachine, exposed.code)
	assert.Contains(t, exposed.errOut, "PAIRING_EXPOSED")

	t.Setenv("REMEMBER_HOME", "relative")

	relative := run(t, args)

	assert.Equal(t, cli.ExitMachine, relative.code)
	assert.Contains(t, relative.errOut, "INVALID_HOME")
}
