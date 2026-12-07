package app_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// home gives the test a home folder of its own, short enough for its socket, and an environment
// that points there and holds nothing else of Remember.
func home(t *testing.T) config.Home {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "remember-app-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, name := range []string{"REMEMBER_LOG_LEVEL", "REMEMBER_LOG_PRETTY", "REMEMBER_NETWORK", "REMEMBER_ADDRESS", "REMEMBER_PUBLIC_URL"} {
		t.Setenv(name, "")
	}
	t.Setenv("REMEMBER_HOME", dir)
	return config.Home{Dir: dir}
}

// longHome gives the test a home folder whose socket is longer than a Unix socket takes, and an
// environment that points there, as home does.
func longHome(t *testing.T) config.Home {
	t.Helper()
	long := config.Home{Dir: filepath.Join(home(t).Dir, strings.Repeat("h", config.MaxSocketPath))}
	require.Greater(t, len(long.Socket()), config.MaxSocketPath)
	t.Setenv("REMEMBER_HOME", long.Dir)
	return long
}

// newAdmin returns the administration of the server of home, over its socket.
func newAdmin(t *testing.T, home config.Home) client.Admin {
	t.Helper()
	admin, err := client.NewAdmin(home)
	require.NoError(t, err)
	return admin
}

// serverConfig is the configuration of the server of the home of the test.
func serverConfig(t *testing.T) config.Server {
	t.Helper()
	cfg, err := config.LoadServer()
	require.NoError(t, err)
	return cfg
}

// serverOwner is the owner the servers of the tests make at their first start, whatever the
// account and the host they run on.
var serverOwner = person.Owner{Name: "grace", Machine: "studio"}

// fakes replaces what the server would reach outside the machine: the embedder, whose model it
// would download, by a fake that is ready at once, and the account and the host it runs on by
// serverOwner. The models are never called.
func fakes() fx.Option {
	return fx.Options(
		fx.Decorate(func() embedding.Embedder { return embeddingtest.NewFake("bge-m3", 8) }),
		fx.Replace(serverOwner),
	)
}

// get asks the server of home for its version over its socket, and returns what it answers.
func get(t *testing.T, home config.Home) string {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", home.Socket())
		},
	}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://remember/v1/version", nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var body bytes.Buffer
	_, err = body.ReadFrom(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, body.String())
	return body.String()
}

// run runs the program with the commands of sys, args and stdin as its input, as Program.Execute
// does, and returns its exit code and what it wrote on its stdout and its stderr.
func run(ctx context.Context, sys app.System, stdin io.Reader, args ...string) (int, string, string) {
	var stdout, stderr syncBuffer
	code := runWith(ctx, sys, stdin, &stdout, &stderr, args...)
	return code, stdout.String(), stderr.String()
}

// runWith is run, writing to stdout and stderr as it goes.
func runWith(ctx context.Context, sys app.System, stdin io.Reader, stdout, stderr *syncBuffer, args ...string) int {
	root := cli.Program{Name: "remember", Commands: app.CommandsOf(sys)}.Command()
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.ExecuteContext(ctx); err != nil {
		_, _ = fmt.Fprintf(stderr, "remember: %v\n", err)
		return cli.Code(err)
	}
	return 0
}

// syncBuffer is a buffer two goroutines write and read.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p) //nolint:wrapcheck // a buffer
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
