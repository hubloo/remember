package app_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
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
