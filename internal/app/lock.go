package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"go.uber.org/fx"
	"golang.org/x/sys/unix"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
)

// Lock is the hold of the running server on its home folder. Every module that keeps something in
// the home folder takes its path from the Lock, so that the server holds the folder before any of
// them starts, and lets it go after every one of them stopped.
type Lock struct {
	home config.Home
}

// Home is the home folder the server holds.
func (l Lock) Home() config.Home {
	return l.home
}

// newLock returns the Lock of home, which the server takes as it starts, before any other module,
// and lets go as it stops, after them: the kernel lets it go too when the process dies. A home
// another server holds fails the start with transport.ErrServerRunning.
func newLock(lc fx.Lifecycle, home config.Home) Lock {
	var held *os.File
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			f, err := hold(home)
			held = f
			return err
		},
		OnStop: func(context.Context) error {
			if err := held.Close(); err != nil {
				return fmt.Errorf("let go of the home folder: %w", err)
			}
			return nil
		},
	})
	return Lock{home: home}
}

// hold creates the home folder and the folder of the server for their owner alone, and locks the
// lock of the server without waiting, until the file it returns is closed.
func hold(home config.Home) (*os.File, error) {
	if err := home.Ensure(); err != nil {
		return nil, err //nolint:wrapcheck // already says what failed
	}
	path := home.ServerLock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the folder of the server: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the path of the home folder
	if err != nil {
		return nil, fmt.Errorf("open the lock of the server: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("another remember server runs on %s: %w", home.Dir, transport.ErrServerRunning)
		}
		return nil, fmt.Errorf("lock the home folder: %w", err)
	}
	return f, nil
}
