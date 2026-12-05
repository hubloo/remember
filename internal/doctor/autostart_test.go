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
	"github.com/hubloo/remember/internal/doctor/mocks"
)

// program returns an executable file the autostart of a test can run.
func program(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remember")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700))
	return path
}

// installed is an autostart that starts the server of home, from program, with path for its PATH.
func installed(t *testing.T, home config.Home, program, path string) *automocks.Autostart {
	t.Helper()
	return installedAs(t, autostart.State{
		Installed: true,
		Server:    autostart.Server{Program: program, Home: home.Dir, Path: path},
		Path:      path,
		Loaded:    true, Running: true, PID: 42,
	})
}

// installedAs is an autostart whose server is in state.
func installedAs(t *testing.T, state autostart.State) *automocks.Autostart {
	t.Helper()
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(state, nil).Maybe()
	a.EXPECT().Where().Return("/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist").Maybe()
	return a
}

// notInstalled is an autostart that starts nothing.
func notInstalled(t *testing.T) *automocks.Autostart {
	t.Helper()
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, nil).Maybe()
	return a
}

// newProvider returns the provider claude-code, whose program Find answers in path.
func newProvider(t *testing.T, path string, program doctor.Program, err error) *mocks.Provider {
	t.Helper()
	p := mocks.NewProvider(t)
	p.EXPECT().Type().Return("claude-code").Maybe()
	p.EXPECT().Title().Return("Claude Code").Maybe()
	p.EXPECT().Command().Return("claude").Maybe()
	p.EXPECT().Find(mock.Anything, path).Return(program, err).Maybe()
	return p
}

func TestAutostartCheckPassesAServerThatStartsAndFindsItsPrograms(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, home, program(t), "/Users/you/.local/bin:/usr/bin:/bin")
	provider := newProvider(t, "/Users/you/.local/bin:/usr/bin:/bin", doctor.Program{Path: "/Users/you/.local/bin/claude"}, nil)
	check := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider})

	result := check.Run(t.Context())

	assert.Equal(t, "autostart", check.Name())
	assert.Equal(t, doctor.OK("the server starts with your session (/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist); "+
		"its PATH finds claude at /Users/you/.local/bin/claude"), result)
}

func TestAutostartCheckSaysTheSessionThatHoldsTheServer(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installedAs(t, autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir, Path: "/usr/bin"},
		Path: "/usr/bin", Loaded: true, Session: "gui/501",
	})
	provider := newProvider(t, "/usr/bin", doctor.Program{Path: "/usr/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.OK("the server starts with your session (/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist) "+
		"in gui/501; its PATH finds claude at /usr/bin/claude"), result)
}

func TestAutostartCheckWarnsOfAServerNoBootStarts(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installedAs(t, autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir, Path: "/usr/bin"},
		Path: "/usr/bin", Loaded: true, Session: "user/501", Background: true, Running: true, PID: 42,
	})
	provider := newProvider(t, "/usr/bin", doctor.Program{Path: "/usr/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.Warn("the server runs in user/501, the background session of the account: "+
		"after a restart it runs again only once the account logs in; its PATH finds claude at /usr/bin/claude",
		"log in at the screen (automatic login does it at each boot, when FileVault is off), "+
			"then run `remember install` again: the server then starts with the graphical session"), result)
}

func TestAutostartCheckWarnsOfAServerNoBootStartsAfterAPathThatMissesItsProgram(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installedAs(t, autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir, Path: "/usr/bin"},
		Path: "/usr/bin", Loaded: true, Session: "user/501", Background: true,
	})
	provider := newProvider(t, "/usr/bin", doctor.Program{}, doctor.ErrNotInstalled)
	provider.EXPECT().FindInstalled(mock.Anything).Return(doctor.Program{Path: "/Users/you/.local/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "but its PATH misses claude, and runs the one at /Users/you/.local/bin/claude; "+
		"the server runs in user/501, the background session of the account")
	assert.Contains(t, result.Fix, "run `remember install` again from a shell where `claude` runs")
	assert.Contains(t, result.Fix, "log in at the screen")
}

func TestAutostartCheckLooksInThePathTheSessionGivesAServerThatSetsNone(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installedAs(t, autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir},
		Path: "/usr/bin:/bin", Loaded: true,
	})
	provider := newProvider(t, "/usr/bin:/bin", doctor.Program{Path: "/usr/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.StatusOK, result.Status)
	assert.Contains(t, result.Finding, "its PATH finds claude at /usr/bin/claude")
}

func TestAutostartCheckWarnsOfAServerTheSessionDoesNotHold(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installedAs(t, autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir, Path: "/usr/bin"},
		Path: "/usr/bin",
	})
	provider := newProvider(t, "/usr/bin", doctor.Program{Path: "/usr/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.Warn("the server starts with your session (/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist), "+
		"but the session does not hold it now: it starts again at your next login at the screen",
		"run `remember install` again to start it now"), result)
}

func TestAutostartCheckWarnsOfAPathThatMissesTheProgramInstalled(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, home, program(t), "/usr/bin:/bin")
	provider := newProvider(t, "/usr/bin:/bin", doctor.Program{}, doctor.ErrNotInstalled)
	provider.EXPECT().FindInstalled(mock.Anything).Return(doctor.Program{Path: "/Users/you/.local/bin/claude"}, nil)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.Warn("the server starts with your session (/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist), "+
		"but its PATH misses claude, and runs the one at /Users/you/.local/bin/claude",
		"run `remember install` again from a shell where `claude` runs: the server takes its PATH"), result)
}

func TestAutostartCheckFailsAProgramTheServerCannotFind(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, home, program(t), "/usr/bin")
	provider := newProvider(t, "/usr/bin", doctor.Program{}, doctor.ErrNotInstalled)
	provider.EXPECT().FindInstalled(mock.Anything).Return(doctor.Program{}, doctor.ErrNotInstalled)

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.Fail("the server does not find claude, which it runs for its models, in its PATH nor where its installers put it",
		"install Claude Code, then run `remember install` again from a shell where `claude` runs: the server takes its PATH"), result)
}

func TestAutostartCheckFailsAProgramItCannotRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, home, program(t), "/usr/bin")
	provider := newProvider(t, "/usr/bin", doctor.Program{}, errors.New("exit status 1"))

	result := doctor.NewAutostartCheck(home, a, []doctor.Provider{provider}).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "claude cannot be read where the server runs it: exit status 1", result.Finding)
}

func TestAutostartCheckSaysNothingOfProgramsWithoutProviders(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{
		Installed: true, Server: autostart.Server{Program: program(t), Home: home.Dir + "/"}, Loaded: true,
	}, nil)
	a.EXPECT().Where().Return("")

	result := doctor.NewAutostartCheck(home, a, nil).Run(t.Context())

	assert.Equal(t, doctor.OK("the server starts with your session"), result)
}

func TestAutostartCheckWarnsOfAServerThatDoesNotStartWithTheSession(t *testing.T) {
	t.Parallel()
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, nil)

	result := doctor.NewAutostartCheck(newHome(t), a, nil).Run(t.Context())

	assert.Equal(t, doctor.Warn("the server does not start with your session: it stops when its shell does",
		"run `remember install`"), result)
}

func TestAutostartCheckWarnsOnASystemItCannotStartTheServerOn(t *testing.T) {
	t.Parallel()
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, autostart.ErrUnsupported)

	result := doctor.NewAutostartCheck(newHome(t), a, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Fix, "remember serve")
}

func TestAutostartCheckFailsAStateItCannotRead(t *testing.T) {
	t.Parallel()
	a := automocks.NewAutostart(t)
	a.EXPECT().State(mock.Anything).Return(autostart.State{}, autostart.ErrMalformed)

	result := doctor.NewAutostartCheck(newHome(t), a, nil).Run(t.Context())

	assert.Equal(t, doctor.Fail("how the server starts cannot be read: MALFORMED_DEFINITION", "run `remember install` again"), result)
}

func TestAutostartCheckFailsAServerOfAnotherHome(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, config.Home{Dir: "/Users/you/.remember"}, program(t), "")

	result := doctor.NewAutostartCheck(home, a, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Equal(t, "the server that starts with your session keeps its memory in /Users/you/.remember, not "+home.Dir, result.Finding)
	assert.Contains(t, result.Fix, "REMEMBER_HOME")
}

func TestAutostartCheckFailsAProgramTheSessionCannotRun(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	a := installed(t, home, filepath.Join(t.TempDir(), "gone"), "")

	result := doctor.NewAutostartCheck(home, a, nil).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "INVALID_SERVER")
	assert.Contains(t, result.Fix, "go install github.com/hubloo/remember@latest")
}
