package doctor_test

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/autostart"
	automocks "github.com/hubloo/remember/internal/autostart/mocks"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
)

// names returns the names of checks, in their order.
func names(checks doctor.Checks) []string {
	out := make([]string, len(checks))
	for i, check := range checks {
		out[i] = check.Name()
	}
	return out
}

// namedAgent is an agent of name, which the tests of the list only name.
func namedAgent(t *testing.T, name string) *mocks.Agent {
	t.Helper()
	agent := mocks.NewAgent(t)
	agent.EXPECT().Name().Return(name)
	return agent
}

// typedProvider is a provider of typ, which the tests of the list only type.
func typedProvider(t *testing.T, typ string) *mocks.Provider {
	t.Helper()
	provider := mocks.NewProvider(t)
	provider.EXPECT().Type().Return(typ).Maybe()
	return provider
}

// serverHome is a home whose environment is the one of the test, with a database: the home of the
// server.
func serverHome(t *testing.T) config.Home {
	t.Helper()
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	t.Setenv("REMEMBER_NETWORK", "")
	writeDatabase(t, home, 10)
	return home
}

func TestNewChecksChecksTheMachineWithoutADatabase(t *testing.T) {
	t.Parallel()

	checks := doctor.NewChecks(doctor.Sources{
		Home:      newHome(t),
		Autostart: automocks.NewAutostart(t),
		Agents:    []doctor.Agent{namedAgent(t, "codex"), namedAgent(t, "claude-code")},
		Providers: []doctor.Provider{typedProvider(t, "claude-code")},
	})

	assert.Equal(t, []string{"home", "claude-code", "codex", "hooks-log"}, names(checks))
}

func TestNewChecksChecksTheServerWhereItsDatabaseIs(t *testing.T) {
	home := serverHome(t)

	checks := doctor.NewChecks(doctor.Sources{
		Home:      home,
		Autostart: automocks.NewAutostart(t),
		Agents:    []doctor.Agent{namedAgent(t, "claude-code")},
		Providers: []doctor.Provider{typedProvider(t, "onnx"), typedProvider(t, "claude-code")},
	})

	assert.Equal(t, []string{"home", "claude-code", "hooks-log", "running", "autostart", "config", "login", "database"}, names(checks))
}

func TestNewChecksChecksTheLoginOnceForTheProvidersOfOneType(t *testing.T) {
	home := serverHome(t)
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte(""+
		"providers:\n"+
		"  work: { type: claude-code }\n"+
		"models:\n"+
		"  strong: { provider: work, model: opus }\n"), 0o600))
	keep(t, home, "claude")
	keep(t, home, "work")
	provider := typedProvider(t, "claude-code")
	provider.EXPECT().Title().Return("Claude Code")

	checks := doctor.NewChecks(doctor.Sources{Home: home, Autostart: notInstalled(t), Providers: []doctor.Provider{provider}})

	require.Equal(t, []string{"home", "hooks-log", "running", "autostart", "config", "login", "database"}, names(checks))
	assert.Equal(t, doctor.OK("Claude Code runs with the key kept for claude, work"), checks[5].Run(t.Context()))
}

func TestNewChecksLeavesOutTheLoginOfAProviderNotChecked(t *testing.T) {
	home := serverHome(t)

	checks := doctor.NewChecks(doctor.Sources{
		Home:      home,
		Autostart: automocks.NewAutostart(t),
		Providers: []doctor.Provider{typedProvider(t, "codex")},
	})

	assert.Equal(t, []string{"home", "hooks-log", "running", "autostart", "config", "database"}, names(checks))
}

func TestNewChecksReportsAConfigurationTheServerRefuses(t *testing.T) {
	home := serverHome(t)
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte("unknown: true\n"), 0o600))

	checks := doctor.NewChecks(doctor.Sources{
		Home:      home,
		Autostart: automocks.NewAutostart(t),
		Providers: []doctor.Provider{typedProvider(t, "claude-code")},
	})

	require.Equal(t, []string{"home", "hooks-log", "running", "autostart", "config", "database"}, names(checks))
	assert.Equal(t, doctor.StatusFail, checks[4].Run(t.Context()).Status)
}

func TestNewChecksReadsTheHooksLogAtTheTimeGiven(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.WriteFile(home.HooksLog(), []byte(logLine("error", time.Hour)), 0o600))

	checks := doctor.NewChecks(doctor.Sources{Home: home, Now: func() time.Time { return now }})

	assert.Equal(t, doctor.StatusWarn, checks[1].Run(t.Context()).Status)
}

func TestModuleGivesTheChecksOfTheAgentsAndProvidersGiven(t *testing.T) {
	t.Parallel()
	agent := namedAgent(t, "claude-code")
	var checks doctor.Checks

	fxtest.New(t,
		fx.Supply(newHome(t)),
		fx.Provide(
			func() autostart.Autostart { return automocks.NewAutostart(t) },
			doctor.AsAgent(func() doctor.Agent { return agent }),
			doctor.AsProvider(func() doctor.Provider { return typedProvider(t, "claude-code") }),
		),
		doctor.Module,
		fx.Populate(&checks),
	).RequireStart().RequireStop()

	assert.Equal(t, []string{"home", "claude-code", "hooks-log"}, names(checks))
}

func TestModuleNeedsTheAutostart(t *testing.T) {
	t.Parallel()

	app := fx.New(fx.NopLogger, fx.Supply(newHome(t)), doctor.Module, fx.Invoke(func(doctor.Checks) {}))

	require.Error(t, app.Err())
}
