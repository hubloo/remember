package doctor_test

import (
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/doctor"
)

func TestRunningCheckPassesAServerThatAnswers(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", home.Socket())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	check := doctor.NewRunningCheck(home)

	result := check.Run(t.Context())

	assert.Equal(t, "running", check.Name())
	assert.Equal(t, doctor.OK("the server listens on "+home.Socket()), result)
}

func TestRunningCheckFailsWithoutAServer(t *testing.T) {
	t.Parallel()
	home := newHome(t)

	result := doctor.NewRunningCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server does not run: nothing listens on "+home.Socket(), result.Finding)
	assert.Contains(t, result.Fix, "remember install")
	assert.Contains(t, result.Fix, home.ServerLog())
}

func TestRunningCheckFailsAHomeWhoseSocketDoesNotFit(t *testing.T) {
	t.Parallel()
	home := longHome(t)

	result := doctor.NewRunningCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "INVALID_HOME")
	assert.Contains(t, result.Finding, home.Socket())
	assert.Equal(t, "set REMEMBER_HOME to a shorter path, or join a server over the network", result.Fix)
}

func TestRunningCheckFailsAServerThatLeftItsSocket(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", home.Socket())
	require.NoError(t, err)
	// A listener closed without unlinking its socket is a server that stopped.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, ln.Close())

	result := doctor.NewRunningCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server does not run: it stopped and left its socket "+home.Socket(), result.Finding)
}

func TestRunningCheckFailsASocketItCannotReach(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.Chmod(home.ServerDir(), 0o000))
	t.Cleanup(func() { _ = os.Chmod(home.ServerDir(), 0o700) })

	result := doctor.NewRunningCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "the socket of the server cannot be reached")
}
