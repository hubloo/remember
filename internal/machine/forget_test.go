package machine_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// forgetting answers a forget of the id it is asked, and keeps what it was asked.
func forgetting(asked *rememberv1.ForgetRequest) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readMessage(r, asked); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
			return
		}
		writeMessage(w, r, http.StatusOK, &rememberv1.ForgetResponse{Forgotten: asked.GetId()})
	}
}

func TestForgetDeletesWhatTheMemoryHoldsUnderAnID(t *testing.T) {
	home := homes(t)
	asked := &rememberv1.ForgetRequest{}
	serveSocket(t, home, api{"POST /v1/forget": forgetting(asked)})

	r := run(t, []string{"forget", "#1204"})

	require.Equal(t, 0, r.code, r.errOut)
	assert.Equal(t, "forgotten #1204\n", r.out)
	assert.Equal(t, uint64(1204), asked.GetId())
}

// keptRecall writes the state of a session of home whose recall the hooks kept, holding records
// 1204 and 1205, and returns its file.
func keptRecall(t *testing.T, home config.Home) string {
	t.Helper()
	sessions := filepath.Join(home.ClientDir(), "sessions")
	require.NoError(t, os.MkdirAll(sessions, 0o700))
	state := filepath.Join(sessions, "5f0c2a1e-7b3d-4c8e-9a61-2d4f6b8e0c13.json")
	require.NoError(t, os.WriteFile(state, []byte(`{"turn":1,"recalls":[{"turn":1,"far":true,"answer":`+
		`{"state":"RECALL_STATE_READY","items":[{"id":"1204","firstLine":"The beds have no crop."},{"id":"1205"}]}}]}`), 0o600))
	return state
}

func TestForgetStrikesTheRecordOutOfTheRecallsTheHooksKeep(t *testing.T) {
	for name, forget := range map[string]http.HandlerFunc{
		"forgotten":                forgetting(&rememberv1.ForgetRequest{}),
		"forgotten from elsewhere": failing(http.StatusNotFound, "NOT_FOUND"),
	} {
		t.Run(name, func(t *testing.T) {
			home := homes(t)
			serveSocket(t, home, api{"POST /v1/forget": forget})
			state := keptRecall(t, home)

			run(t, []string{"forget", "#1204"})

			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "1204")
			assert.Contains(t, string(data), "1205")
		})
	}
}

func TestForgetRefusesWhatTheMemoryDoesNotHold(t *testing.T) {
	home := homes(t)
	serveSocket(t, home, api{"POST /v1/forget": failing(http.StatusNotFound, "NOT_FOUND")})

	r := run(t, []string{"forget", "12"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: #12 is not in the memory; nothing was forgotten\n", r.errOut)
}

func TestForgetRefusesWhatIsNoID(t *testing.T) {
	homes(t)

	r := run(t, []string{"forget", "everything"})

	assert.Equal(t, cli.ExitRefused, r.code)
	assert.Equal(t, "remember: the argument is no id: an id is a number from 1, such as 1204 or #1204\n", r.errOut)
}

func TestForgetSaysWhatAFailureMeansForTheRecord(t *testing.T) {
	home := homes(t)

	unreachable := run(t, []string{"forget", "12"})

	assert.Equal(t, cli.ExitMachine, unreachable.code)
	assert.Contains(t, unreachable.errOut, "the server of this machine is unreachable")
	assert.Contains(t, unreachable.errOut, "; nothing was forgotten\n")

	serveSocket(t, home, api{"POST /v1/forget": failing(http.StatusInternalServerError, "INTERNAL")})

	failed := run(t, []string{"forget", "12"})

	assert.Equal(t, cli.ExitFailed, failed.code)
	assert.Equal(t, "remember: POST /v1/forget: INTERNAL (500): it failed; it may be forgotten or not: forgetting it again is safe\n", failed.errOut)
}

func TestForgetNeedsAHomeAndAPairing(t *testing.T) {
	home := homes(t)
	exposePairing(t, home)

	exposed := run(t, []string{"forget", "12"})

	assert.Equal(t, cli.ExitMachine, exposed.code)
	assert.Contains(t, exposed.errOut, "PAIRING_EXPOSED")

	t.Setenv("REMEMBER_HOME", "relative")

	relative := run(t, []string{"forget", "12"})

	assert.Equal(t, cli.ExitMachine, relative.code)
	assert.Contains(t, relative.errOut, "INVALID_HOME")
}
