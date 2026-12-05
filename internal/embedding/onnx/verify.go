package onnx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
)

// cheap bounds the files Verify hashes: a larger one, the weights of a model, gigabytes that take
// seconds to hash, is checked by its size alone.
const cheap = 64 << 20

// Verify tells, reading alone and fetching nothing, whether the downloads folder holds the files
// the embedder of the model name runs on, as the server fetches them: those of the model and of
// ONNX Runtime for this platform, each at its pinned size, and with its pinned checksum when it
// holds 64 MiB at most. It fails with download.ErrAbsent for a file not fetched yet,
// download.ErrChecksum for one that differs from its pin, embedding.ErrUnknownModel for a model
// it does not know, and ErrUnsupportedPlatform on a platform no runtime is pinned for.
func Verify(ctx context.Context, folder download.Folder, name string) error {
	m, ok := models[name]
	if !ok {
		return fmt.Errorf("%w: %q; onnx runs %s", embedding.ErrUnknownModel, name, strings.Join(modelNames(), ", "))
	}
	platform := runtime.GOOS + "/" + runtime.GOARCH
	lib, ok := runtimes[platform]
	if !ok {
		return fmt.Errorf("%w: ONNX Runtime is pinned for %s, not %s", ErrUnsupportedPlatform, strings.Join(platforms(), ", "), platform)
	}
	return verify(ctx, folder, append(m.files(), lib))
}

// verify checks each of artifacts in folder, the first that is not as its pin says failing.
func verify(ctx context.Context, folder download.Folder, artifacts []download.Artifact) error {
	for _, a := range artifacts {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("verify %s: %w", a.Path, context.Cause(ctx))
		}
		if err := verifyFile(filepath.Join(string(folder), filepath.FromSlash(a.Path)), a.Pin); err != nil {
			return fmt.Errorf("verify %s: %w", a.Path, err)
		}
	}
	return nil
}

// verifyFile checks that the file at path is the one of pin: by its size, and by its checksum too
// when it is cheap to hash.
func verifyFile(path string, pin download.Pin) error {
	f, err := os.Open(path) //nolint:gosec // a file of the downloads folder
	if errors.Is(err, fs.ErrNotExist) {
		return download.ErrAbsent
	}
	if err != nil {
		return err //nolint:wrapcheck // verify says which file
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err //nolint:wrapcheck // verify says which file
	}
	if !info.Mode().IsRegular() || info.Size() != pin.Size {
		return fmt.Errorf("%w: %d bytes, not %d", download.ErrChecksum, info.Size(), pin.Size)
	}
	if pin.Size > cheap {
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err //nolint:wrapcheck // verify says which file
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != pin.SHA256 {
		return fmt.Errorf("%w: sha256 %s, not %s", download.ErrChecksum, got, pin.SHA256)
	}
	return nil
}
