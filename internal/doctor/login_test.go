package doctor_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
	automocks "github.com/hubloo/remember/internal/autostart/mocks"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
)

// claude is the program of the tests of the login.
var claude = doctor.Program{Path: "/Users/you/.local/bin/claude", Version: "2.1.336"}

// keep keeps a key for the provider name in the secrets of home.
func keep(t *testing.T, home config.Home, name string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(home.Secrets(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home.Secrets(), name), []byte("sealed"), 0o600))
}

func TestLoginCheckPassesAProgramLoggedIn(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{LoggedIn: true, Method: "claude.ai"}, nil)
	check := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"})

	result := check.Run(t.Context())

	assert.Equal(t, "login", check.Name())
	assert.Equal(t, doctor.OK("Claude Code is logged in (claude.ai)"), result)
}

func TestLoginCheckPassesALoginWithoutAMethod(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{LoggedIn: true}, nil)

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.OK("Claude Code is logged in"), result)
}

func TestLoginCheckRunsTheProgramAsTheSessionStartsTheServer(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	provider := newProvider(t, "/Users/you/.local/bin:/usr/bin", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{Path: "/Users/you/.local/bin:/usr/bin", WithSession: true}).
		Return(doctor.Login{LoggedIn: true}, nil)

	result := doctor.NewLoginCheck(home, installed(t, home, program(t), "/Users/you/.local/bin:/usr/bin"), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.StatusOK, result.Status)
}

func TestLoginCheckFailsAProgramNotLoggedIn(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{}, nil)

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.Fail("Claude Code is not logged in for this account, and the server runs its models with it",
		"run `claude` once and log in, or keep a key for claude: `remember provider key claude`"), result)
}

func TestLoginCheckPassesProvidersThatAllHaveAKey(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	keep(t, home, "claude")
	keep(t, home, "work")

	result := doctor.NewLoginCheck(home, notInstalled(t), newProvider(t, "", claude, nil), []string{"claude", "work"}).Run(t.Context())

	assert.Equal(t, doctor.OK("Claude Code runs with the key kept for claude, work"), result)
}

func TestLoginCheckNamesAProviderWithoutAKey(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	keep(t, home, "claude")
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{}, nil)

	result := doctor.NewLoginCheck(home, notInstalled(t), provider, []string{"claude", "work"}).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "run `claude` once and log in, or keep a key for work: `remember provider key work`", result.Fix)
}

func TestLoginCheckAsksTheLoginWithoutProviders(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{}, nil)

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "run `claude` once and log in", result.Fix)
}

func TestLoginCheckFindsTheProgramWhereItWasInstalled(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", doctor.Program{}, doctor.ErrNotInstalled)
	provider.EXPECT().FindInstalled(mock.Anything).Return(claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{LoggedIn: true, Method: "claude.ai"}, nil)

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.OK("Claude Code is logged in (claude.ai)"), result)
}

func TestLoginCheckFailsAProgramNotInstalled(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", doctor.Program{}, doctor.ErrNotInstalled)
	provider.EXPECT().FindInstalled(mock.Anything).Return(doctor.Program{}, doctor.ErrNotInstalled)

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.Fail("Claude Code is not installed where the server looks for claude",
		"install Claude Code, then run `remember install` again from a shell where `claude` runs: the server takes its PATH"), result)
}

func TestLoginCheckFailsAProgramItCannotRead(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", doctor.Program{}, errors.New("exit status 2"))

	result := doctor.NewLoginCheck(newHome(t), notInstalled(t), provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "Claude Code cannot be read: exit status 2", result.Finding)
}

func TestLoginCheckFailsALoginItCannotRead(t *testing.T) {
	t.Parallel()
	provider := newProvider(t, "", claude, nil)
	provider.EXPECT().Login(mock.Anything, claude, doctor.Start{}).Return(doctor.Login{}, errors.New("claude auth status printed no status"))
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, autostart.ErrUnsupported)

	result := doctor.NewLoginCheck(newHome(t), a, provider, []string{"claude"}).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "whether Claude Code is logged in cannot be read: claude auth status printed no status", result.Finding)
}
