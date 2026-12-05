package app_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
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

// serverConfig is the configuration of the server of the home of the test.
func serverConfig(t *testing.T) config.Server {
	t.Helper()
	cfg, err := config.LoadServer()
	require.NoError(t, err)
	return cfg
}

// fakes replaces what the server would reach outside the machine: the embedder, whose model it
// would download, by a fake that is ready at once. The models are never called.
func fakes() fx.Option {
	return fx.Decorate(func() embedding.Embedder { return embeddingtest.NewFake("bge-m3", 8) })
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
