package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// lines reads the JSON lines of a log.
func lines(t *testing.T, log string) []map[string]any {
	t.Helper()
	var got []map[string]any
	for line := range strings.Lines(log) {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil {
			got = append(got, entry)
		}
	}
	return got
}

// serving runs remember serve until the test ends, once it said it listens on its socket, and
// returns what it logged and the end of the command.
func serving(t *testing.T, sys app.System) (*syncBuffer, func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var logs syncBuffer
	done := make(chan int, 1)
	go func() {
		program := cli.Program{Name: "remember", Commands: app.CommandsOf(sys)}
		done <- program.Execute(ctx, []string{"serve"}, &logs, &logs)
	}()
	deadline := time.After(30 * time.Second)
	for !strings.Contains(logs.String(), `"listener":"socket"`) {
		select {
		case code := <-done:
			cancel()
			t.Fatalf("serve ended with %d: %s", code, logs.String())
		case <-deadline:
			cancel()
			t.Fatalf("serve never listened: %s", logs.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	stopped := -1
	stop := func() int {
		if stopped >= 0 {
			return stopped
		}
		cancel()
		select {
		case stopped = <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("serve did not stop")
		}
		return stopped
	}
	t.Cleanup(func() { stop() })
	return &logs, stop
}

func TestServeLogsItsStartItsListenersAndItsStop(t *testing.T) {
	home := home(t)
	logs, stop := serving(t, app.System{Serve: []fx.Option{fakes()}})

	assert.Contains(t, get(t, home), "api_versions")
	assert.Equal(t, 0, stop(), "a server asked to stop exits cleanly")

	entries := lines(t, logs.String())
	require.NotEmpty(t, entries)
	assert.Equal(t, app.StartingMessage, entries[0]["message"], "its first line says it starts")
	assert.Equal(t, home.Dir, entries[0]["home"])
	listening := map[string]any{}
	for _, entry := range entries {
		if entry["message"] == app.ListeningMessage {
			listening = entry
		}
	}
	assert.Equal(t, "socket", listening["listener"])
	assert.Equal(t, "unix:"+home.Socket(), listening["address"])
	assert.Equal(t, "stopped", entries[len(entries)-1]["message"])
}

func TestServeExitsCleanlyWhenAnotherServerHoldsTheHome(t *testing.T) {
	home := home(t)
	serving(t, app.System{Serve: []fx.Option{fakes()}})

	code, stdout, stderr := run(t.Context(), app.System{Serve: []fx.Option{fakes()}}, nil, "serve")

	assert.Equal(t, 0, code, "the session does not start it again and again")
	assert.Empty(t, stdout)
	entries := lines(t, stderr)
	last := entries[len(entries)-1]
	assert.Equal(t, app.RunningMessage, last["message"])
	assert.Equal(t, home.Dir, last["home"])
	assert.Contains(t, get(t, home), "api_versions", "the first server still serves")
}

func TestServeRefusesAConfigurationItCannotRun(t *testing.T) {
	home(t)
	t.Setenv("REMEMBER_NETWORK", "mtls")

	code, _, stderr := run(t.Context(), app.System{}, nil, "serve")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "NO_PUBLIC_URL")
}

func TestServeRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	home := longHome(t)

	code, _, stderr := run(t.Context(), app.System{Serve: []fx.Option{fakes()}}, nil, "serve")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "INVALID_HOME")
	assert.Contains(t, stderr, home.Socket())
	assert.NoDirExists(t, home.Dir, "nothing is made")
}

func TestServeRefusesAProviderTypeNoImplementationRuns(t *testing.T) {
	home := home(t)
	require.NoError(t, os.WriteFile(home.ConfigFile(), []byte(""+
		"providers:\n"+
		"  other: { type: gpt }\n"+
		"models:\n"+
		"  fast: { provider: other, model: any }\n"), 0o600))

	code, _, stderr := run(t.Context(), app.System{Serve: []fx.Option{fakes()}}, nil, "serve")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "CANNOT_RUN")
	assert.Contains(t, stderr, "gpt")
}

func TestServeRefusesALogLevelItDoesNotKnow(t *testing.T) {
	home(t)
	t.Setenv("REMEMBER_LOG_LEVEL", "loud")

	code, _, stderr := run(t.Context(), app.System{}, nil, "serve")

	assert.Equal(t, cli.ExitRefused, code)
	assert.Contains(t, stderr, "loud")
}

func TestServeFailsWhenTheServerCannotStart(t *testing.T) {
	home(t)
	broken := fx.Invoke(func(lc fx.Lifecycle) {
		lc.Append(fx.StartHook(func() error { return errors.New("broken") }))
	})

	code, _, stderr := run(t.Context(), app.System{Serve: []fx.Option{fakes(), broken}}, nil, "serve")

	assert.Equal(t, cli.ExitFailed, code)
	assert.Contains(t, stderr, "remember: start the server")
}
