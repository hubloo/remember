package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// lockRetry is how long lock waits before it tries again to take the lock another process holds,
// which holds it for the few milliseconds of reading or writing a file.
const lockRetry = 2 * time.Millisecond

// lock holds the lock of the folder until the function it returns is called. The lock is the
// kernel's, so a process that dies releases it. It is tried without blocking, and tried again
// until ctx ends: a process blocked in the kernel would not hear its context.
func (f *files) lock(ctx context.Context) (func(), error) {
	file, err := os.OpenFile(filepath.Join(f.dir, lockName), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the lock of the folder
	if err != nil {
		return nil, fmt.Errorf("open the lock of the queues: %w", err)
	}
	fd := int(file.Fd()) //nolint:gosec // a file descriptor fits an int
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(lockRetry):
			continue
		}
		break
	}
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("lock the queues: %w", err)
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

// lockIfAny holds the lock of the folder as lock does, or returns nil when there is no folder, and
// so no queue, rather than make it.
func (f *files) lockIfAny(ctx context.Context) (func(), error) {
	if _, err := os.Stat(f.dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return f.lock(ctx)
}
