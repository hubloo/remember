package app_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/app"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/client/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// answers makes admin answer each status in turn, then the last one again.
func answers(t *testing.T, statuses ...*rememberv1.EmbedderStatus) *mocks.Admin {
	t.Helper()
	admin := mocks.NewAdmin(t)
	for i, s := range statuses {
		call := admin.EXPECT().GetStatus(mock.Anything, mock.Anything).Return(&rememberv1.GetStatusResponse{Embedder: s}, nil)
		if i < len(statuses)-1 {
			call.Once()
		}
	}
	return admin
}

// fetching is a status of bge-m3 fetching its files, each done of total bytes.
func fetching(downloads ...*rememberv1.Download) *rememberv1.EmbedderStatus {
	return &rememberv1.EmbedderStatus{Model: "bge-m3", Downloads: downloads}
}

func TestWatchShowsEachTenthOfEachFileUntilTheEmbedderIsReady(t *testing.T) {
	model := func(done int64) *rememberv1.Download {
		return &rememberv1.Download{Path: "bge-m3/model.onnx_data", DoneBytes: done, TotalBytes: 2_200_000_000}
	}
	admin := answers(t,
		fetching(&rememberv1.Download{Path: "onnxruntime.zip", DoneBytes: 0, TotalBytes: 30_000_000}),
		fetching(model(0)),
		fetching(model(100_000_000)),
		fetching(model(250_000_000)),
		fetching(model(260_000_000)),
		&rememberv1.EmbedderStatus{Model: "bge-m3", Ready: true},
	)
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &out)

	require.NoError(t, err)
	assert.Equal(t, "Loading the embedding model bge-m3: Ctrl-C stops watching, not the server.\n"+
		"Fetching its files once, with its runtime:\n"+
		"  onnxruntime.zip: 0 % of 30 MB\n"+
		"  bge-m3/model.onnx_data: 0 % of 2.2 GB\n"+
		"  bge-m3/model.onnx_data: 10 % of 2.2 GB\n"+
		"The embedding model bge-m3 is ready.\n", out.String())
}

func TestWatchSaysItLoadsAModelItsServerFetchedBefore(t *testing.T) {
	admin := answers(t, fetching(), fetching(), &rememberv1.EmbedderStatus{Model: "bge-m3", Ready: true})
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &out)

	require.NoError(t, err)
	assert.Equal(t, "Loading the embedding model bge-m3: Ctrl-C stops watching, not the server.\n"+
		"The embedding model bge-m3 is ready.\n", out.String())
}

func TestWatchSaysAtOnceAnEmbedderReady(t *testing.T) {
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), answers(t, &rememberv1.EmbedderStatus{Model: "bge-m3", Ready: true}), time.Millisecond, &out)

	require.NoError(t, err)
	assert.Equal(t, "The embedding model bge-m3 is ready.\n", out.String())
}

func TestWatchStopsWhenItsCallerStopsWatching(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	admin := mocks.NewAdmin(t)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, *rememberv1.GetStatusRequest) (*rememberv1.GetStatusResponse, error) {
			cancel()
			return &rememberv1.GetStatusResponse{Embedder: fetching()}, nil
		})
	var out bytes.Buffer

	err := app.WatchEmbedder(ctx, admin, time.Hour, &out)

	require.NoError(t, err, "the server goes on")
	assert.Contains(t, out.String(), "The server goes on in the background")
}

func TestWatchStopsWhenItsCallerStopsWatchingDuringAQuestion(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	admin := mocks.NewAdmin(t)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, *rememberv1.GetStatusRequest) (*rememberv1.GetStatusResponse, error) {
			cancel()
			return nil, context.Canceled
		})
	var out bytes.Buffer

	err := app.WatchEmbedder(ctx, admin, time.Hour, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "The server goes on in the background")
}

func TestWatchSaysWhenTheServerTriesAgain(t *testing.T) {
	retry := time.Date(2026, 12, 5, 9, 30, 0, 0, time.Local)
	failed := &rememberv1.EmbedderStatus{Model: "bge-m3", Error: "no route to host", RetryAt: timestamppb.New(retry)}
	admin := answers(t, failed, failed, &rememberv1.EmbedderStatus{Model: "bge-m3", Ready: true})
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &out)

	require.NoError(t, err)
	assert.Contains(t, out.String(), "The embedding model is not ready: no route to host; the server tries again at 09:30:00.\n")
	assert.Equal(t, 1, bytes.Count(out.Bytes(), []byte("no route to host")), "an error is said once")
}

func TestWatchEndsWhenTheEmbedderCanNeverBeReady(t *testing.T) {
	admin := answers(t, &rememberv1.EmbedderStatus{Model: "bge-m3", Error: "UNSUPPORTED_PLATFORM: linux/riscv64"})
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &out)

	require.ErrorIs(t, err, app.ErrEmbedderBroken)
	assert.Equal(t, cli.ExitFailed, cli.Code(err))
	assert.Contains(t, err.Error(), "UNSUPPORTED_PLATFORM")
}

func TestWatchSaysWhenTheServerCannotBeAsked(t *testing.T) {
	admin := mocks.NewAdmin(t)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).Return(nil, errors.New("INTERNAL"))

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &bytes.Buffer{})

	require.ErrorContains(t, err, "ask the server how it stands: INTERNAL")
}

func TestWatchAsksAgainAServerThatRestarts(t *testing.T) {
	admin := mocks.NewAdmin(t)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).Return(nil, client.ErrUnreachable).Times(3)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).Return(
		&rememberv1.GetStatusResponse{Embedder: &rememberv1.EmbedderStatus{Model: "bge-m3", Ready: true}}, nil).Once()
	var out bytes.Buffer

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &out)

	require.NoError(t, err)
	assert.Equal(t, "The embedding model bge-m3 is ready.\n", out.String())
}

func TestWatchGivesUpOnAServerItCannotReachForAMinuteOfPolls(t *testing.T) {
	admin := mocks.NewAdmin(t)
	admin.EXPECT().GetStatus(mock.Anything, mock.Anything).Return(nil, client.ErrUnreachable)
	start := time.Now()

	err := app.WatchEmbedder(t.Context(), admin, time.Millisecond, &bytes.Buffer{})

	require.ErrorIs(t, err, client.ErrUnreachable)
	assert.GreaterOrEqual(t, time.Since(start), 60*time.Millisecond, "sixty polls")
}

func TestSizeWritesMegabytesOrGigabytes(t *testing.T) {
	assert.Equal(t, "0 MB", app.Size(0))
	assert.Equal(t, "30 MB", app.Size(30_000_000))
	assert.Equal(t, "1.0 GB", app.Size(1_000_000_000))
	assert.Equal(t, "2.3 GB", app.Size(2_270_000_000))
}
