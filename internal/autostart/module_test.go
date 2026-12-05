package autostart_test

import (
	"errors"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/mocks"
)

// system is a System for goos that opens a, counting how many times it was opened in opened.
func system(goos string, a autostart.Autostart, opened *int) autostart.System {
	return autostart.System{GOOS: goos, Open: func() (autostart.Autostart, error) {
		*opened++
		return a, nil
	}}
}

func TestPickOpensTheAutostartOfTheSystem(t *testing.T) {
	t.Parallel()
	darwin, linux := mocks.NewAutostart(t), mocks.NewAutostart(t)
	var darwinOpened, linuxOpened int

	a, err := autostart.Pick("darwin", []autostart.System{
		system("linux", linux, &linuxOpened), system("darwin", darwin, &darwinOpened),
	})

	require.NoError(t, err)
	assert.Same(t, darwin, a)
	assert.Equal(t, 1, darwinOpened)
	assert.Zero(t, linuxOpened, "only the one picked is opened")
}

func TestPickFailsWhenTheAutostartCannotBeOpened(t *testing.T) {
	t.Parallel()
	broken := autostart.System{GOOS: "darwin", Open: func() (autostart.Autostart, error) {
		return nil, errors.New("no home folder")
	}}

	_, err := autostart.Pick("darwin", []autostart.System{broken})

	require.ErrorContains(t, err, "open the autostart of darwin: no home folder")
}

func TestPickRefusesTwoAutostartsForOneSystem(t *testing.T) {
	t.Parallel()
	var opened int

	_, err := autostart.Pick("darwin", []autostart.System{
		system("darwin", mocks.NewAutostart(t), &opened), system("darwin", mocks.NewAutostart(t), &opened),
	})

	require.ErrorContains(t, err, "two autostarts are for darwin")
	assert.Zero(t, opened)
}

func TestPickRefusesEverythingOnASystemNoneIsFor(t *testing.T) {
	t.Parallel()

	a, err := autostart.Pick("plan9", nil)

	require.NoError(t, err)
	require.ErrorIs(t, a.Install(t.Context(), autostart.Server{}), autostart.ErrUnsupported)
	require.ErrorIs(t, a.Uninstall(t.Context()), autostart.ErrUnsupported)
	state, err := a.State(t.Context())
	require.ErrorIs(t, err, autostart.ErrUnsupported)
	require.ErrorContains(t, err, "on plan9 yet")
	assert.Equal(t, autostart.State{}, state)
	assert.Empty(t, a.Where())
}

func TestModuleProvidesTheAutostartOfTheSystemTheProgramRunsOn(t *testing.T) {
	t.Parallel()
	here := mocks.NewAutostart(t)
	var opened int
	var a autostart.Autostart

	fxtest.New(t,
		autostart.Module,
		fx.Provide(autostart.AsSystem(func() autostart.System { return system(runtime.GOOS, here, &opened) })),
		fx.Provide(autostart.AsSystem(func() autostart.System { return system("plan9", nil, &opened) })),
		fx.Populate(&a),
	).RequireStart().RequireStop()

	assert.Same(t, here, a)
	assert.Equal(t, 1, opened)
}
