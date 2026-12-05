package sealed

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/hubloo/remember/internal/secret"
)

// serverKeySize is the size of the key of the server, in bytes: 256 bits, for AES-256.
const serverKeySize = 32

// loadServerKey reads the key of the server at path, making it when the file does not exist yet,
// and reports whether this call made it.
func loadServerKey(path string) ([]byte, bool, error) {
	key, err := readServerKey(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return key, false, err
	}
	made, err := createServerKey(path)
	if err != nil {
		return nil, false, err
	}
	key, err = readServerKey(path)
	if err != nil {
		return nil, false, err
	}
	return key, made, nil
}

// readServerKey reads the key of the server at path, refusing a file open to others than its owner
// or of another size than a key: the errors name the file and what is wrong with it, never a byte
// of it.
func readServerKey(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // the path comes from the configuration
	if err != nil {
		return nil, fmt.Errorf("open the key of the server: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect the key of the server: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no file: %w", path, secret.ErrInvalidServerKey)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("%s has the mode %04o, open to others than its owner, where a key of the server has 0600: %w", path, perm, secret.ErrServerKeyExposed)
	}
	if info.Size() != serverKeySize {
		return nil, fmt.Errorf("%s holds %d bytes, where a key of the server holds %d: %w", path, info.Size(), serverKeySize, secret.ErrInvalidServerKey)
	}
	key := make([]byte, serverKeySize)
	if _, err := io.ReadFull(f, key); err != nil {
		return nil, fmt.Errorf("read the key of the server: %w", err)
	}
	return key, nil
}

// createServerKey writes a new key to a temporary file, then links it into place: the link fails
// when another process made the key meanwhile, so a key is never overwritten nor seen half written.
// It reports whether its own key took the place.
func createServerKey(path string) (bool, error) {
	key := make([]byte, serverKeySize)
	_, _ = rand.Read(key)
	defer clear(key)
	dir := filepath.Dir(path)
	if err := makeDir(dir); err != nil {
		return false, err
	}
	tmp, err := writeTemp(dir, filepath.Base(path), key)
	if err != nil {
		return false, fmt.Errorf("write the key of the server: %w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, path); err != nil {
		// Another process linked its key first, maybe not synced yet: the key read next must
		// survive a power loss as much as one made here.
		if errors.Is(err, fs.ErrExist) {
			return false, syncDir(dir)
		}
		return false, fmt.Errorf("store the key of the server: %w", err)
	}
	return true, syncDir(dir)
}

// sweepServerKey removes the temporary files that a making of the key of the server at path left
// when its process died before it could: each holds a key of the server, never used. A process
// making the key at that very moment loses its link, and fails rather than make another key.
func sweepServerKey(path string) error {
	dir, prefix := filepath.Dir(path), "."+filepath.Base(path)+"-"
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the folder %s: %w", dir, err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove what a making of the key of the server left: %w", err)
		}
	}
	return nil
}

// makeDir makes dir, readable by its owner alone, and syncs its parent: a folder made here must
// reach the disk before the files it holds are counted on.
func makeDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("make the folder %s: %w", dir, err)
	}
	return syncDir(filepath.Dir(dir))
}

// writeTemp writes data to a new file of dir only its owner reads, named after name and hidden,
// synced to the disk, and returns its path for the caller to move into place, then remove.
func writeTemp(dir, name string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return "", fmt.Errorf("create a file in %s: %w", dir, err)
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("write %s: %w", tmp.Name(), err)
	}
	return tmp.Name(), nil
}

// syncDir flushes the entries of a folder: without it, a power loss right after a file is moved in
// could lose a key, or the key of the server that seals every other.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("open the folder %s: %w", dir, err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync the folder %s: %w", dir, err)
	}
	return nil
}
