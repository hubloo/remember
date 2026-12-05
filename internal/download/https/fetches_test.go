package https_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/https"
)

func TestTellsTheFetchesHowFarAFetchStands(t *testing.T) {
	s := newServer(t)
	half := len(weights) / 2
	release := make(chan struct{})
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(weights)))
		_, _ = w.Write(weights[:half])
		w.(http.Flusher).Flush() //nolint:forcetypeassert // the writer of net/http
		<-release
		_, _ = w.Write(weights[half:])
	})
	fetches := download.NewFetches()
	d := mustDownloads(t, download.Folder(t.TempDir()), zerolog.Nop(), https.Options{Client: s.Client(), Fetches: fetches})
	done := make(chan error, 1)
	go func() {
		_, err := d.Fetch(context.Background(), s.artifact())
		done <- err
	}()

	require.Eventually(t, func() bool {
		running := fetches.Running()
		return len(running) == 1 && running[0].Done >= int64(half)
	}, 10*time.Second, 5*time.Millisecond)
	running := fetches.Running()
	assert.Equal(t, "models/weights.bin", running[0].Path)
	assert.Equal(t, int64(len(weights)), running[0].Total)
	close(release)
	require.NoError(t, <-done)
	assert.Empty(t, fetches.Running(), "a fetch over is forgotten")
}

func TestForgetsAFetchThatFailed(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(weights)))
		_, _ = w.Write(weights[:10])
	})
	fetches := download.NewFetches()
	d := mustDownloads(t, download.Folder(t.TempDir()), zerolog.Nop(), https.Options{Client: s.Client(), Fetches: fetches})

	_, err := d.Fetch(t.Context(), s.artifact())

	require.Error(t, err)
	assert.Empty(t, fetches.Running())
}

func TestModuleTakesTheFetchesOfTheServer(t *testing.T) {
	fetches := download.NewFetches()
	var d download.Downloads
	fxtest.New(t,
		fx.Supply(download.Folder(t.TempDir()), zerolog.Nop(), fetches),
		https.Module,
		fx.Populate(&d),
	).RequireStart().RequireStop()

	assert.NotNil(t, d)
	assert.Empty(t, fetches.Running())
}
