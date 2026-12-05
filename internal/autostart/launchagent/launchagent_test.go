package launchagent_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/autostarttest"
	"github.com/hubloo/remember/internal/autostart/launchagent"
	"github.com/hubloo/remember/internal/autostart/launchagent/mocks"
)

// gui is the graphical session of the account of the tests, and user its background domain.
var (
	gui  = launchagent.Domain{Name: "gui/501"}
	user = launchagent.Domain{Name: "user/501", Background: true}
)

// session is a Launchd that holds its jobs in memory, each running once loaded, in the domain it
// gives. Like bootstrap, it loads only a job whose property list exists, and refuses a label it
// holds already.
type session struct {
	mu     sync.Mutex
	domain launchagent.Domain
	loaded map[string]launchagent.Domain
}

func newSession() *session {
	return &session{domain: gui, loaded: map[string]launchagent.Domain{}}
}

func (s *session) Domain(context.Context) (launchagent.Domain, error) {
	return s.domain, nil
}

func (s *session) Load(_ context.Context, domain launchagent.Domain, label, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(path); err != nil {
		return err
	}
	if _, ok := s.loaded[label]; ok {
		return errors.New("bootstrap: the session holds " + label + " already")
	}
	s.loaded[label] = domain
	return nil
}

func (s *session) Unload(_ context.Context, label string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.loaded, label)
	return nil
}

func (s *session) Job(_ context.Context, label string) (launchagent.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	domain, ok := s.loaded[label]
	if !ok {
		return launchagent.Job{}, nil
	}
	return launchagent.Job{Loaded: true, Domain: domain, Running: true, PID: 4242}, nil
}

func TestContract(t *testing.T) {
	t.Parallel()
	autostarttest.Run(t, func(t *testing.T) autostart.Autostart {
		return launchagent.New(t.TempDir(), newSession())
	})
}

func TestInstallWritesTheJobAndStartsIt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	a := launchagent.New(home, newSession())
	server := autostarttest.Server(t)
	server.Path = "/Users/you/.local/bin:/usr/bin:/bin"

	require.NoError(t, a.Install(t.Context(), server))

	path := filepath.Join(home, "Library", "LaunchAgents", "io.github.hubloo.remember.plist")
	assert.Equal(t, path, a.Where())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(launchagent.Encode(server, false)), string(data))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o644), info.Mode().Perm(), "launchd refuses a job others may write")
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing is left beside the job")
	info, err = os.Stat(filepath.Dir(server.Log()))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm(), "the folder of the log is its owner's alone")
	state, err := a.State(t.Context())
	require.NoError(t, err)
	assert.Equal(t, autostart.State{
		Installed: true, Server: server, Path: server.Path, Loaded: true, Session: "gui/501", Running: true, PID: 4242,
	}, state)
}

func TestInstallStartsTheServerInTheBackgroundDomainOfAnAccountWithoutAScreen(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	launchd := newSession()
	launchd.domain = user
	a := launchagent.New(home, launchd)
	server := autostarttest.Server(t)

	require.NoError(t, a.Install(t.Context(), server))

	data, err := os.ReadFile(a.Where())
	require.NoError(t, err)
	assert.Equal(t, string(launchagent.Encode(server, true)), string(data))
	state, err := a.State(t.Context())
	require.NoError(t, err)
	assert.True(t, state.Loaded)
	assert.Equal(t, "user/501", state.Session)
	assert.True(t, state.Background)
}

func TestInstallFailsWhenTheSessionOfTheAccountCannotBeFound(t *testing.T) {
	t.Parallel()
	launchd := mocks.NewLaunchd(t)
	a := launchagent.New(t.TempDir(), launchd)
	launchd.EXPECT().Domain(mock.Anything).Return(launchagent.Domain{}, errors.New("print refused")).Once()

	err := a.Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "find the session of the account: print refused")
	assert.NoFileExists(t, a.Where(), "nothing is written")
}

func TestStateGivesAServerWithoutAPathTheOneOfLaunchd(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	server := autostarttest.Server(t)
	server.Path = ""
	require.NoError(t, a.Install(t.Context(), server))

	state, err := a.State(t.Context())

	require.NoError(t, err)
	assert.Equal(t, "/usr/bin:/bin:/usr/sbin:/sbin", state.Path)
}

func TestInstallStopsTheServerInstalledBeforeThenStartsTheNewOne(t *testing.T) {
	t.Parallel()
	launchd := mocks.NewLaunchd(t)
	a := launchagent.New(t.TempDir(), launchd)
	mock.InOrder(
		launchd.EXPECT().Domain(mock.Anything).Return(gui, nil).Once(),
		launchd.EXPECT().Unload(mock.Anything, launchagent.Label).Return(nil).Once(),
		launchd.EXPECT().Load(mock.Anything, gui, launchagent.Label, a.Where()).Return(nil).Once(),
	)

	require.NoError(t, a.Install(t.Context(), autostarttest.Server(t)))
}

func TestInstallKeepsTheServerBeforeWhenItCannotBeStopped(t *testing.T) {
	t.Parallel()
	launchd := mocks.NewLaunchd(t)
	a := launchagent.New(t.TempDir(), launchd)
	launchd.EXPECT().Domain(mock.Anything).Return(gui, nil).Once()
	launchd.EXPECT().Unload(mock.Anything, launchagent.Label).Return(errors.New("bootout refused")).Once()

	err := a.Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "stop the server installed before: bootout refused")
}

func TestInstallFailsWhenTheServerCannotStart(t *testing.T) {
	t.Parallel()
	launchd := mocks.NewLaunchd(t)
	a := launchagent.New(t.TempDir(), launchd)
	launchd.EXPECT().Domain(mock.Anything).Return(gui, nil).Once()
	launchd.EXPECT().Unload(mock.Anything, launchagent.Label).Return(nil).Once()
	launchd.EXPECT().Load(mock.Anything, gui, launchagent.Label, a.Where()).Return(errors.New("bootstrap refused")).Once()

	err := a.Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "start the server: bootstrap refused")
}

func TestInstallFailsWhereTheFolderOfTheLogCannotBeCreated(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), mocks.NewLaunchd(t))
	server := autostarttest.Server(t)
	require.NoError(t, os.WriteFile(server.Home, nil, 0o600))

	err := a.Install(t.Context(), server)

	require.ErrorContains(t, err, "create the folder of the log of the server")
	assert.NoFileExists(t, a.Where())
}

func TestInstallFailsWhereTheFolderCannotBeCreated(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(home, "Library"), nil, 0o600))

	err := launchagent.New(home, newSession()).Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "create "+filepath.Join(home, "Library", "LaunchAgents"))
}

func TestInstallFailsWhereTheFolderCannotBeWritten(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "Library", "LaunchAgents")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := launchagent.New(home, newSession()).Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "write "+filepath.Join(dir, "io.github.hubloo.remember.plist"))
}

func TestInstallFailsWhereTheJobCannotBeReplaced(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	require.NoError(t, os.MkdirAll(filepath.Join(a.Where(), "inside"), 0o700))

	err := a.Install(t.Context(), autostarttest.Server(t))

	require.ErrorContains(t, err, "write "+a.Where())
}

func TestUninstallKeepsTheJobWhenTheServerCannotBeStopped(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, launchagent.New(home, newSession()).Install(t.Context(), autostarttest.Server(t)))
	launchd := mocks.NewLaunchd(t)
	a := launchagent.New(home, launchd)
	launchd.EXPECT().Unload(mock.Anything, launchagent.Label).Return(errors.New("bootout refused")).Once()

	err := a.Uninstall(t.Context())

	require.ErrorContains(t, err, "stop the server: bootout refused")
	assert.FileExists(t, a.Where())
}

func TestUninstallFailsWhereTheJobCannotBeRemoved(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	require.NoError(t, a.Install(t.Context(), autostarttest.Server(t)))
	dir := filepath.Dir(a.Where())
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	require.ErrorContains(t, a.Uninstall(t.Context()), "remove "+a.Where())
}

func TestStateFailsWhenTheSessionCannotBeAsked(t *testing.T) {
	t.Parallel()
	launchd := mocks.NewLaunchd(t)
	launchd.EXPECT().Job(mock.Anything, launchagent.Label).Return(launchagent.Job{}, errors.New("print refused")).Once()

	_, err := launchagent.New(t.TempDir(), launchd).State(t.Context())

	require.ErrorContains(t, err, "look for the server in the session: print refused")
}

func TestStateFailsWhereTheJobCannotBeRead(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	require.NoError(t, os.MkdirAll(a.Where(), 0o700))

	_, err := a.State(t.Context())

	require.ErrorContains(t, err, "read "+a.Where())
}

func TestStateOfAJobItCannotReadBack(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	require.NoError(t, os.MkdirAll(filepath.Dir(a.Where()), 0o700))
	require.NoError(t, os.WriteFile(a.Where(), []byte("bplist00"), 0o600))

	_, err := a.State(t.Context())

	require.ErrorIs(t, err, autostart.ErrMalformed)
	require.ErrorContains(t, err, "read "+a.Where())
}

func TestStateOfAServerLoadedWhoseJobWasRemoved(t *testing.T) {
	t.Parallel()
	a := launchagent.New(t.TempDir(), newSession())
	require.NoError(t, a.Install(t.Context(), autostarttest.Server(t)))
	require.NoError(t, os.Remove(a.Where()))

	state, err := a.State(t.Context())

	require.NoError(t, err)
	assert.Equal(t, autostart.State{Loaded: true, Session: "gui/501", Running: true, PID: 4242}, state)
}
