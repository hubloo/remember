package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
)

// holding returns a process that holds home once it starts.
func holding(t *testing.T, home config.Home) *fxtest.App {
	t.Helper()
	var lock app.Lock
	a := fxtest.New(t, fx.Supply(home), fx.Provide(app.NewLock), fx.Populate(&lock))
	assert.Equal(t, home, lock.Home())
	return a
}

func TestLockHoldsTheHomeForOneServer(t *testing.T) {
	home := config.Home{Dir: filepath.Join(home(t).Dir, "home")}
	first := holding(t, home)
	first.RequireStart()

	err := holding(t, home).Start(t.Context())

	require.ErrorIs(t, err, transport.ErrServerRunning)
	assert.Contains(t, err.Error(), home.Dir)
	first.RequireStop()
	holding(t, home).RequireStart().RequireStop()
}

func TestLockMakesTheHomeForItsOwnerAlone(t *testing.T) {
	home := config.Home{Dir: filepath.Join(home(t).Dir, "home")}

	holding(t, home).RequireStart().RequireStop()

	for _, dir := range []string{home.Dir, home.ServerDir()} {
		info, err := os.Stat(dir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), dir)
	}
	info, err := os.Stat(home.ServerLock())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestLockRefusesAHomeItCannotMake(t *testing.T) {
	err := holding(t, config.Home{Dir: "relative"}).Start(t.Context())

	require.ErrorIs(t, err, config.ErrInvalidHome)
}

func TestLockSaysWhenTheFolderOfTheServerCannotBeMade(t *testing.T) {
	home := home(t)
	require.NoError(t, os.WriteFile(home.ServerDir(), nil, 0o600))

	err := holding(t, home).Start(t.Context())

	require.ErrorContains(t, err, "create the folder of the server")
}

func TestLockSaysWhenTheLockCannotBeOpened(t *testing.T) {
	home := home(t)
	require.NoError(t, os.MkdirAll(home.ServerLock(), 0o700))

	err := holding(t, home).Start(t.Context())

	require.ErrorContains(t, err, "open the lock of the server")
}
