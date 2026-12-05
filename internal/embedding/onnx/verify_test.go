package onnx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
)

// pinned returns the artifact at rel pinned to content, written in folder when write says so.
func pinned(t *testing.T, folder, rel, content string, write bool) download.Artifact {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	a := download.Artifact{Path: rel, Pin: download.Pin{Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}}
	if write {
		place := filepath.Join(folder, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(place), 0o700))
		require.NoError(t, os.WriteFile(place, []byte(content), 0o600))
	}
	return a
}

func TestVerifyPassesTheFilesOfTheirPins(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	artifacts := []download.Artifact{
		pinned(t, folder, "tiny/tokenizer.json", `{"model":{}}`, true),
		pinned(t, folder, "tiny/model.onnx", "graph", true),
	}

	require.NoError(t, verify(t.Context(), download.Folder(folder), artifacts))
}

func TestVerifyFailsAFileNotFetchedYet(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	artifacts := []download.Artifact{
		pinned(t, folder, "tiny/tokenizer.json", "{}", true),
		pinned(t, folder, "tiny/model.onnx", "graph", false),
	}

	err := verify(t.Context(), download.Folder(folder), artifacts)

	require.ErrorIs(t, err, download.ErrAbsent)
	assert.EqualError(t, err, "verify tiny/model.onnx: DOWNLOAD_ABSENT")
}

func TestVerifyFailsAFileOfAnotherSize(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	a := pinned(t, folder, "tiny/model.onnx", "graph", true)
	a.Pin.Size = 6

	err := verify(t.Context(), download.Folder(folder), []download.Artifact{a})

	require.ErrorIs(t, err, download.ErrChecksum)
	assert.Contains(t, err.Error(), "5 bytes, not 6")
}

func TestVerifyFailsAFolderInPlaceOfAFile(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	a := pinned(t, folder, "tiny/model.onnx", "graph", false)
	require.NoError(t, os.MkdirAll(filepath.Join(folder, "tiny", "model.onnx"), 0o700))

	err := verify(t.Context(), download.Folder(folder), []download.Artifact{a})

	require.ErrorIs(t, err, download.ErrChecksum)
}

func TestVerifyFailsACheapFileThatDiffersFromItsChecksum(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	a := pinned(t, folder, "tiny/model.onnx", "graph", true)
	b := pinned(t, t.TempDir(), "tiny/model.onnx", "grapH", false)
	a.Pin.SHA256 = b.Pin.SHA256

	err := verify(t.Context(), download.Folder(folder), []download.Artifact{a})

	require.ErrorIs(t, err, download.ErrChecksum)
	assert.Contains(t, err.Error(), "sha256")
}

func TestVerifyChecksTheSizeAloneOfAFileTooLargeToHash(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	place := filepath.Join(folder, "tiny", "model.onnx_data")
	require.NoError(t, os.MkdirAll(filepath.Dir(place), 0o700))
	f, err := os.Create(place)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(cheap+1), "a sparse file, which takes no room")
	require.NoError(t, f.Close())
	a := download.Artifact{Path: "tiny/model.onnx_data", Pin: download.Pin{Size: cheap + 1, SHA256: "not hashed"}}

	require.NoError(t, verify(t.Context(), download.Folder(folder), []download.Artifact{a}))
}

func TestVerifyFailsAFileItCannotRead(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	a := pinned(t, folder, "tiny/model.onnx", "graph", true)
	require.NoError(t, os.Chmod(filepath.Join(folder, "tiny", "model.onnx"), 0o000))

	err := verify(t.Context(), download.Folder(folder), []download.Artifact{a})

	require.Error(t, err)
	require.NotErrorIs(t, err, download.ErrAbsent)
	require.NotErrorIs(t, err, download.ErrChecksum)
}

func TestVerifyStopsOnceItsContextEnds(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := verify(ctx, download.Folder(folder), []download.Artifact{pinned(t, folder, "tiny/model.onnx", "graph", true)})

	require.ErrorIs(t, err, context.Canceled)
}

func TestVerifyLooksForTheModelAndTheRuntimeOfThePlatform(t *testing.T) {
	t.Parallel()
	_, pinnedHere := runtimes[runtime.GOOS+"/"+runtime.GOARCH]
	if !pinnedHere {
		t.Skip("skipped: no runtime pinned for " + runtime.GOOS + "/" + runtime.GOARCH)
	}

	err := Verify(t.Context(), download.Folder(t.TempDir()), "bge-m3")

	require.ErrorIs(t, err, download.ErrAbsent)
	assert.Contains(t, err.Error(), models["bge-m3"].tokenizer.Path, "the first file the server fetches")
}

func TestVerifyRefusesAModelItDoesNotKnow(t *testing.T) {
	t.Parallel()

	err := Verify(t.Context(), download.Folder(t.TempDir()), "bge-small")

	require.ErrorIs(t, err, embedding.ErrUnknownModel)
}
