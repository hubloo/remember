package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// session is the session of the account as the tests fake it: Install runs remember serve in the
// process, with the environment of the server, its stdout and its stderr appended to its log.
type session struct {
	t *testing.T
	// serve are the modules the server it starts adds.
	serve []fx.Option
	// idle keeps Install from starting the server; fail is what Install returns.
	idle bool
	fail error
	// before is written to the log before the server starts, as the server it replaces would.
	before string
	// background holds the server in the background session of the account, as a Mac without a
	// graphical session does.
	background bool

	mu        sync.Mutex
	installed *autostart.Server
	stop      func()
	removed   bool
}

func (s *session) Install(_ context.Context, server autostart.Server) error {
	if s.fail != nil {
		return s.fail
	}
	s.halt()
	s.mu.Lock()
	s.installed = &server
	s.mu.Unlock()
	if s.idle {
		return s.write(server.Log())
	}
	for name, value := range server.Environment() {
		s.t.Setenv(name, value)
	}
	require.NoError(s.t, os.MkdirAll(filepath.Dir(server.Log()), 0o700))
	log, err := os.OpenFile(server.Log(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(s.t, err)
	_, err = log.WriteString(s.before)
	require.NoError(s.t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = log.Close() }()
		program := cli.Program{Name: "remember", Commands: app.CommandsOf(app.System{Serve: s.serve})}
		program.Execute(ctx, []string{"serve"}, log, log)
	}()
	s.mu.Lock()
	s.stop = func() { cancel(); <-done }
	s.mu.Unlock()
	// The server stops before the environment it reads goes back to the one of the test.
	s.t.Cleanup(s.halt)
	return nil
}

// write appends what comes before the server to the log at path, when there is something.
func (s *session) write(path string) error {
	if s.before == "" {
		return nil
	}
	require.NoError(s.t, os.MkdirAll(filepath.Dir(path), 0o700))
	log, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the log of a test
	require.NoError(s.t, err)
	_, err = log.WriteString(s.before)
	require.NoError(s.t, err)
	return log.Close()
}

// halt stops the server Install started.
func (s *session) halt() {
	s.mu.Lock()
	stop := s.stop
	s.stop = nil
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (s *session) Uninstall(context.Context) error {
	if s.fail != nil {
		return s.fail
	}
	s.halt()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installed, s.removed = nil, true
	return nil
}

func (s *session) State(context.Context) (autostart.State, error) {
	if s.fail != nil {
		return autostart.State{}, s.fail
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.installed == nil {
		return autostart.State{}, nil
	}
	state := autostart.State{Installed: true, Server: *s.installed, Loaded: true, Session: "gui/501", Running: s.stop != nil}
	if s.background {
		state.Session, state.Background = "user/501", true
	}
	return state, nil
}

func (s *session) Where() string {
	return "/Library/LaunchAgents/io.github.hubloo.remember.plist"
}

// program is a program the session could run, in a temporary folder of the test.
func program(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remember")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700)) //nolint:gosec // an executable
	return path
}

// installing is the system of an install on s.
func installing(t *testing.T, s *session) app.System {
	t.Helper()
	path := program(t)
	return app.System{
		Serve:        s.serve,
		Autostart:    func() (autostart.Autostart, error) { return s, nil },
		Program:      func() (string, error) { return path, nil },
		Check:        app.Check,
		StartTimeout: 30 * time.Second,
		Poll:         10 * time.Millisecond,
		Admin:        func(home config.Home) (client.Admin, error) { return client.NewAdmin(home) },
		StatusPoll:   10 * time.Millisecond,
	}
}

func TestInstallStartsTheServerWithTheSessionAndWaitsForItToListen(t *testing.T) {
	home := home(t)
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/bin:/bin")
	s := &session{t: t, serve: []fx.Option{fakes()}}
	sys := installing(t, s)

	code, stdout, stderr := run(t.Context(), sys, nil, "install")

	require.Equal(t, 0, code, stderr)
	path, _ := sys.Program()
	assert.Equal(t, &autostart.Server{Program: path, Home: home.Dir, Path: "/opt/homebrew/bin:/usr/bin:/bin"}, s.installed,
		"the network is left to the file")
	assert.Contains(t, stdout, s.Where())
	assert.Contains(t, stdout, "It listens on unix:"+home.Socket())
	assert.Contains(t, stdout, "Its log: "+home.ServerLog())
	assert.NotContains(t, stdout, "reach it")
	assert.Contains(t, get(t, home), "api_versions")
}

func TestInstallSaysPlainlyWhenTheServerRunsWithoutAGraphicalSession(t *testing.T) {
	home := home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}, background: true}

	code, stdout, stderr := run(t.Context(), installing(t, s), nil, "install")

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "The server runs now, in the background session of this account (user/501): "+
		"after a restart, it runs again only once the account logs in. After a restart, log in to the account and run "+
		"`remember install` again; logged in at the screen, the server then starts with the graphical session "+
		"(automatic login opens it at each boot, when FileVault is off).\n")
	assert.NotContains(t, stdout, "ssh", "nothing says an ssh login starts it")
	assert.NotContains(t, stdout, "starts with your session")
	assert.Contains(t, stdout, "It listens on unix:"+home.Socket())
}

func TestInstallWaitsForTheNetworkInMTLS(t *testing.T) {
	home := home(t)
	t.Setenv("REMEMBER_ADDRESS", "127.0.0.1:0")
	s := &session{t: t, serve: []fx.Option{fakes()}}

	code, stdout, stderr := run(t.Context(), installing(t, s), nil,
		"install", "--network", "mtls", "--public-url", "https://memory.example.com:7444")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "mtls", s.installed.Network)
	assert.Equal(t, "127.0.0.1:0", s.installed.Address, "the environment of the install goes to the server")
	assert.Equal(t, "https://memory.example.com:7444", s.installed.PublicURL)
	assert.Contains(t, stdout, "It listens on unix:"+home.Socket())
	assert.Contains(t, stdout, "It listens on mtls:127.0.0.1:0")
	assert.Contains(t, stdout, "The machines reach it at https://memory.example.com:7444")
}

func TestInstallRunAgainKeepsTheNetworkOfTheServerItReplaces(t *testing.T) {
	home := home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}}
	code, _, stderr := run(t.Context(), installing(t, s), nil,
		"install", "--network", "mtls", "--address", "127.0.0.1:0", "--public-url", "https://memory.example.com:7444")
	require.Equal(t, 0, code, stderr)
	// The install runs again from a shell that sets nothing.
	for _, name := range []string{"REMEMBER_NETWORK", "REMEMBER_ADDRESS", "REMEMBER_PUBLIC_URL"} {
		t.Setenv(name, "")
	}

	code, stdout, stderr := run(t.Context(), installing(t, s), nil, "install")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "mtls", s.installed.Network)
	assert.Equal(t, "127.0.0.1:0", s.installed.Address)
	assert.Equal(t, "https://memory.example.com:7444", s.installed.PublicURL)
	assert.Contains(t, stdout, "It listens on unix:"+home.Socket())
	assert.Contains(t, stdout, "It listens on mtls:127.0.0.1:0")
}

func TestInstallTurnsTheNetworkOffWhenItsFlagSaysSo(t *testing.T) {
	home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}}
	code, _, stderr := run(t.Context(), installing(t, s), nil,
		"install", "--network", "mtls", "--address", "127.0.0.1:0", "--public-url", "https://memory.example.com:7444")
	require.Equal(t, 0, code, stderr)
	t.Setenv("REMEMBER_NETWORK", "")

	code, stdout, stderr := run(t.Context(), installing(t, s), nil, "install", "--network", "off")

	require.Equal(t, 0, code, stderr)
	assert.Equal(t, "off", s.installed.Network)
	assert.NotContains(t, stdout, "mtls:")
}

func TestInstallStopsWaitingOnCtrlCAndSaysTheServerGoesOn(t *testing.T) {
	home := home(t)
	s := &session{t: t, idle: true}
	ctx, interrupt := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, interrupt)

	code, stdout, stderr := run(ctx, installing(t, s), nil, "install")

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "The server goes on starting in the background")
	assert.Contains(t, stdout, home.ServerLog())
	assert.NotNil(t, s.installed, "the server stays installed")
}

func TestInstallRefusesAConfigurationTheServerWouldRefuse(t *testing.T) {
	home(t)
	s := &session{t: t}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "install", "--network", "mtls")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "NO_PUBLIC_URL")
	assert.Nil(t, s.installed, "nothing is installed")
}

func TestInstallRefusesAServerThatWouldNotStart(t *testing.T) {
	home(t)
	s := &session{t: t}
	sys := installing(t, s)
	sys.Check = func(config.Server) error { return errors.New("UNKNOWN_EMBEDDER_TYPE") }

	code, _, stderr := run(t.Context(), sys, nil, "install")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "UNKNOWN_EMBEDDER_TYPE")
	assert.Nil(t, s.installed)
}

func TestInstallSaysWhyTheServerCouldNotStart(t *testing.T) {
	home := home(t)
	broken := fx.Invoke(func(lc fx.Lifecycle) {
		lc.Append(fx.StartHook(func() error { return errors.New("broken") }))
	})
	s := &session{t: t, serve: []fx.Option{fakes(), broken}}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "install")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "NOT_STARTED")
	assert.Contains(t, stderr, "broken")
	assert.Contains(t, stderr, home.ServerLog())
}

func TestInstallSaysTheServerStartedWithoutItsSocket(t *testing.T) {
	home(t)
	s := &session{t: t, idle: true, before: `{"message":"starting"}` + "\n" + `{"message":"started"}` + "\n"}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "install")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "without its socket")
}

func TestInstallSaysTheServerStartedWithoutItsNetwork(t *testing.T) {
	home(t)
	s := &session{t: t, idle: true, before: `{"message":"starting"}` + "\n" +
		`{"message":"listening","listener":"socket","address":"unix:/r/server/remember.sock"}` + "\n" +
		`{"message":"started"}` + "\n"}

	code, _, stderr := run(t.Context(), installing(t, s), nil,
		"install", "--network", "mtls", "--address", "127.0.0.1:0", "--public-url", "https://memory.example.com")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "without its network")
}

func TestInstallSaysAnotherServerHoldsTheHome(t *testing.T) {
	home(t)
	serving(t, app.System{Serve: []fx.Option{fakes()}})
	s := &session{t: t, serve: []fx.Option{fakes()}}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "install")

	assert.Equal(t, cli.ExitMachine, code)
	assert.Contains(t, stderr, "ANOTHER_SERVER")
}

func TestInstallReadsOnlyWhatTheServerItStartedLogged(t *testing.T) {
	home := home(t)
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	earlier := `{"message":"starting"}` + "\n" + `{"message":"listening","listener":"socket","address":"unix:/old"}` + "\n"
	require.NoError(t, os.WriteFile(home.ServerLog(), []byte(earlier), 0o600))
	s := &session{t: t, idle: true}
	sys := installing(t, s)
	sys.StartTimeout = 200 * time.Millisecond

	code, _, stderr := run(t.Context(), sys, nil, "install")

	assert.Equal(t, cli.ExitGaveUp, code, "the listener of an earlier server is not the new one's")
	assert.Contains(t, stderr, "did not say it listens")
}

func TestInstallLetsTheServerItReplacesStop(t *testing.T) {
	home := home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}, before: "remember: stop the server: slow\n"}

	code, stdout, stderr := run(t.Context(), installing(t, s), nil, "install")

	require.Equal(t, 0, code, stderr)
	assert.Contains(t, stdout, "It listens on unix:"+home.Socket())
}

func TestInstallSaysTheSessionCannotStartTheServer(t *testing.T) {
	home(t)
	s := &session{t: t, fail: autostart.ErrUnsupported}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "install")

	assert.Equal(t, cli.ExitMachine, code)
	assert.Contains(t, stderr, "UNSUPPORTED_SYSTEM")
}

func TestInstallRefusesAProgramTheSessionCannotRun(t *testing.T) {
	home(t)
	s := &session{t: t, fail: autostart.ErrInvalid}

	code, _, _ := run(t.Context(), installing(t, s), nil, "install")

	assert.Equal(t, cli.ExitRefused, code)
}

func TestInstallSaysWhenTheAutostartCannotOpen(t *testing.T) {
	home(t)
	sys := installing(t, &session{t: t})
	sys.Autostart = func() (autostart.Autostart, error) { return nil, autostart.ErrUnsupported }

	code, _, _ := run(t.Context(), sys, nil, "install")

	assert.Equal(t, cli.ExitMachine, code)
}

func TestInstallSaysWhenItCannotFindItsProgram(t *testing.T) {
	home(t)
	sys := installing(t, &session{t: t})
	sys.Program = func() (string, error) { return "", errors.New("no executable") }

	code, _, stderr := run(t.Context(), sys, nil, "install")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "no executable")
}

func TestInstallSaysWhenItCannotReadTheLog(t *testing.T) {
	home := home(t)
	require.NoError(t, os.MkdirAll(home.ServerLog(), 0o700))
	sys := installing(t, &session{t: t, idle: true})

	code, _, stderr := run(t.Context(), sys, nil, "install")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "read the log")
}

func TestUninstallStopsTheServerAndKeepsTheMemory(t *testing.T) {
	home := home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}}
	sys := installing(t, s)
	code, _, stderr := run(t.Context(), sys, nil, "install")
	require.Equal(t, 0, code, stderr)

	code, stdout, stderr := run(t.Context(), sys, nil, "uninstall")

	require.Equal(t, 0, code, stderr)
	assert.True(t, s.removed)
	assert.Contains(t, stdout, "no longer starts with your session")
	assert.Contains(t, stdout, home.Dir)
	assert.DirExists(t, home.ServerDir())
}

func TestUninstallSaysWhenNothingIsInstalled(t *testing.T) {
	home(t)
	s := &session{t: t}

	code, stdout, _ := run(t.Context(), installing(t, s), nil, "uninstall")

	assert.Equal(t, 0, code)
	assert.Equal(t, "The server is not installed.\n", stdout)
	assert.False(t, s.removed)
}

func TestUninstallSaysWhenTheSessionCannotTell(t *testing.T) {
	home(t)
	s := &session{t: t, fail: autostart.ErrUnsupported}

	code, _, stderr := run(t.Context(), installing(t, s), nil, "uninstall")

	assert.Equal(t, cli.ExitMachine, code)
	assert.Contains(t, stderr, "UNSUPPORTED_SYSTEM")
}

func TestUninstallSaysWhenTheAutostartCannotOpen(t *testing.T) {
	home(t)
	sys := installing(t, &session{t: t})
	sys.Autostart = func() (autostart.Autostart, error) { return nil, autostart.ErrUnsupported }

	code, _, _ := run(t.Context(), sys, nil, "uninstall")

	assert.Equal(t, cli.ExitMachine, code)
}

func TestUninstallSaysWhenItCannotStopTheServer(t *testing.T) {
	home(t)
	s := &session{t: t, serve: []fx.Option{fakes()}}
	sys := installing(t, s)
	code, _, stderr := run(t.Context(), sys, nil, "install")
	require.Equal(t, 0, code, stderr)
	broken := &brokenUninstall{session: s}
	sys.Autostart = func() (autostart.Autostart, error) { return broken, nil }

	code, _, stderr = run(t.Context(), sys, nil, "uninstall")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "uninstall the server: bootout")
}

// brokenUninstall is a session that cannot unload the server.
type brokenUninstall struct {
	*session
}

func (b *brokenUninstall) Uninstall(context.Context) error {
	return errors.New("bootout")
}

// downloading is a server whose embedder gets ready once the test says so, fetching its model.
func downloading(t *testing.T) (*session, *embeddingtest.Fake, *download.Fetches) {
	t.Helper()
	pending := embeddingtest.NewPending("bge-m3", 8)
	fetches := download.NewFetches()
	fetches.Report(download.Progress{Path: "bge-m3/model.onnx", Done: 100_000_000, Total: 200_000_000})
	return &session{t: t, serve: []fx.Option{
		fx.Decorate(func() embedding.Embedder { return pending }),
		fx.Decorate(func() *download.Fetches { return fetches }),
	}}, pending, fetches
}

// installing runs remember install on s until the test ends, and returns what it wrote, and its
// end.
func installingInBackground(ctx context.Context, t *testing.T, s *session) (*syncBuffer, chan int) {
	t.Helper()
	var stdout, stderr syncBuffer
	done := make(chan int, 1)
	sys := installing(t, s)
	go func() { done <- runWith(ctx, sys, nil, &stdout, &stderr, "install") }()
	return &stdout, done
}

func TestInstallShowsTheEmbedderGettingReady(t *testing.T) {
	home(t)
	s, pending, fetches := downloading(t)
	stdout, done := installingInBackground(t.Context(), t, s)

	require.Eventually(t, func() bool { return strings.Contains(stdout.String(), "bge-m3/model.onnx: 50 % of 200 MB") },
		30*time.Second, 10*time.Millisecond, stdout.String())
	fetches.End("bge-m3/model.onnx")
	pending.MakeReady()

	select {
	case code := <-done:
		assert.Equal(t, 0, code)
	case <-time.After(30 * time.Second):
		t.Fatal("install never ended")
	}
	assert.Contains(t, stdout.String(), "The embedding model bge-m3 is ready.")
}

func TestInstallStopsWatchingTheEmbedderOnCtrlC(t *testing.T) {
	home := home(t)
	s, _, _ := downloading(t)
	ctx, interrupt := context.WithCancel(t.Context())
	stdout, done := installingInBackground(ctx, t, s)

	require.Eventually(t, func() bool { return strings.Contains(stdout.String(), "50 %") }, 30*time.Second, 10*time.Millisecond)
	interrupt()

	select {
	case code := <-done:
		assert.Equal(t, 0, code)
	case <-time.After(30 * time.Second):
		t.Fatal("install never ended")
	}
	assert.Contains(t, stdout.String(), "The server goes on in the background")
	assert.Contains(t, get(t, home), "api_versions", "the server goes on")
}
