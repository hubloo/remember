package doctor_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	automocks "github.com/hubloo/remember/internal/autostart/mocks"
	"github.com/hubloo/remember/internal/doctor"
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

func TestCommandPrintsTheChecksOfTheMachine(t *testing.T) {
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	agent := newAgent(t, doctor.Program{Path: "/Users/you/.local/bin/claude", Version: "2.1.336"}, nil)

	out, err := runDoctor(t, fx.Provide(
		func() autostart.Autostart { return automocks.NewAutostart(t) },
		doctor.AsAgent(func() doctor.Agent { return agent }),
	))

	require.NoError(t, err)
	assert.Equal(t, ""+
		"ok    home         "+home.Dir+", for its owner alone\n"+
		"ok    claude-code  Claude Code 2.1.336 at /Users/you/.local/bin/claude\n"+
		"ok    hooks-log    the hooks logged nothing yet\n"+
		"\n"+
		"all 3 checks are ok\n", out)
}

func TestCommandFailsWhenACheckFails(t *testing.T) {
	home := newHome(t)
	t.Setenv("REMEMBER_HOME", home.Dir)
	agent := newAgent(t, doctor.Program{}, doctor.ErrNotInstalled)

	out, err := runDoctor(t, fx.Provide(
		func() autostart.Autostart { return automocks.NewAutostart(t) },
		doctor.AsAgent(func() doctor.Agent { return agent }),
	))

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
