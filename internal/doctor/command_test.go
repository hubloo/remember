package doctor_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	automocks "github.com/hubloo/remember/internal/autostart/mocks"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/mocks"
	"github.com/hubloo/remember/internal/keystore"
	keystorefile "github.com/hubloo/remember/internal/keystore/file"
	keymocks "github.com/hubloo/remember/internal/keystore/mocks"
)

// runDoctor runs `remember doctor` with modules, and returns what it printed on its output.
func runDoctor(t *testing.T, modules ...fx.Option) (string, error) {
	t.Helper()
	cmd := doctor.Command(modules...)
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{})
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

// sources provides what the checks need but the home folder and the agents.
func sources(t *testing.T) fx.Option {
	t.Helper()
	return fx.Provide(
		func() autostart.Autostart { return automocks.NewAutostart(t) },
		func() keystore.KeyStore { return keymocks.NewKeyStore(t) },
		func() doctor.Ledger { return mocks.NewLedger(t) },
	)
}

func TestCommandPrintsTheChecksOfTheMachine(t *testing.T) {
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	agent := newAgent(t, doctor.Program{Path: "/Users/you/.local/bin/claude", Version: "2.1.336"}, nil)

	out, err := runDoctor(t, sources(t), fx.Provide(doctor.AsAgent(func() doctor.Agent { return agent })))

	require.ErrorIs(t, err, doctor.ErrChecksFailed, "no server reached")
	lines := strings.Split(out, "\n")
	require.Len(t, lines, 11, out)
	assert.Equal(t, []string{
		"ok    home         " + home.Dir + ", for its owner alone",
		"ok    claude-code  Claude Code 2.1.336 at /Users/you/.local/bin/claude",
		"ok    setup        Claude Code runs the hooks and the MCP server of /bin/sh, its own memory off (/Users/you/.claude/settings.json)",
		"ok    hooks-log    the hooks logged nothing yet",
		"warn  pairing      this machine is paired with no server, and keeps no memory of its own: its agents remember nothing",
	}, lines[:5])
	assert.True(t, strings.HasPrefix(lines[6], "fail  server       the server of this machine cannot be reached: "), lines[6])
	assert.Equal(t, "1 check fails, 1 warns, 4 are ok", lines[9])
}

func TestCommandFailsWhenACheckFails(t *testing.T) {
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	agent := newAgent(t, doctor.Program{}, doctor.ErrNotInstalled)

	out, err := runDoctor(t, sources(t), fx.Provide(doctor.AsAgent(func() doctor.Agent { return agent })))

	require.ErrorIs(t, err, doctor.ErrChecksFailed)
	assert.Contains(t, out, "fail  claude-code  Claude Code is not installed")
}

func TestCommandChecksTheHomeAloneWhenTheEnvironmentRefusesIt(t *testing.T) {
	t.Setenv("REMEMBER_HOME", "relative")

	out, err := runDoctor(t)

	require.ErrorIs(t, err, doctor.ErrChecksFailed)
	assert.True(t, strings.HasPrefix(out, "fail  home  INVALID_HOME"), out)
	assert.True(t, strings.HasSuffix(out, "\n1 check fails\n"), out)
}

func TestCommandFailsWithoutWhatTheChecksNeed(t *testing.T) {
	t.Setenv("REMEMBER_HOME", newHome(t).Dir)

	_, err := runDoctor(t)

	require.ErrorContains(t, err, "assemble the checks")
}

func TestCommandTakesNoArgument(t *testing.T) {
	t.Parallel()
	cmd := doctor.Command()
	cmd.SetArgs([]string{"now"})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})

	require.Error(t, cmd.ExecuteContext(t.Context()))
}

func TestCommandChangesNothingOfAPairedMachineWithoutItsKey(t *testing.T) {
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	pair(t, home, time.Time{})
	before := snapshot(t, home.Dir)

	out, err := runDoctor(t, fx.Provide(
		func() autostart.Autostart { return automocks.NewAutostart(t) },
		func() keystore.KeyStore { return keystorefile.NewReadOnly(home.ClientDir()) },
		func() doctor.Ledger { return mocks.NewLedger(t) },
	))

	require.ErrorIs(t, err, doctor.ErrChecksFailed)
	assert.Contains(t, out, "fail  server     the key of this machine is missing: the server knows the machine by it")
	assert.Equal(t, before, snapshot(t, home.Dir), "the doctor changes nothing")
}
