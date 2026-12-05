package onnx

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/https"
	"github.com/hubloo/remember/pkg/kit/config"
)

// testConfig names the downloads folder the tests read the pinned runtime and tokenizer from,
// laid out as server/downloads/: colony run embedding:e2e fills it.
type testConfig struct {
	Downloads string `env:"REMEMBER_TEST_DOWNLOADS"`
}

// cached returns the path of the file of a in the downloads folder of the tests, checked against
// its pin, and skips the test, saying why, when there is none: a test never downloads it.
func cached(t *testing.T, a download.Artifact) string {
	t.Helper()
	cfg, err := config.Load[testConfig]()
	require.NoError(t, err)
	if cfg.Downloads == "" {
		t.Skipf("skipped: REMEMBER_TEST_DOWNLOADS names no downloads folder to read %s from", a.Path)
	}
	d, err := https.NewDownloads(download.Folder(cfg.Downloads), zerolog.Nop(), https.Options{})
	require.NoError(t, err)
	path, err := d.Find(t.Context(), a)
	if errors.Is(err, download.ErrAbsent) {
		t.Skipf("skipped: %s holds no %s; colony run embedding:e2e fetches it", cfg.Downloads, a.Path)
	}
	require.NoError(t, err)
	return path
}
