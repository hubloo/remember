// Package launchagent starts the server with the session of its account on macOS, through a
// LaunchAgent: a property list in ~/Library/LaunchAgents, which launchd loads at each login, and
// which Install loads at once into the graphical session of the account, or into its background
// domain when it has none, as a headless Mac reached over ssh.
package launchagent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/internal/autostart"
)

// defaultPath is the PATH launchd starts a job with when its definition sets none.
const defaultPath = "/usr/bin:/bin:/usr/sbin:/sbin"

type agent struct {
	dir     string
	launchd Launchd
}

// New returns the Autostart of the account whose home folder is home, which loads its job through
// launchd.
func New(home string, launchd Launchd) autostart.Autostart {
	return &agent{dir: filepath.Join(home, "Library", "LaunchAgents"), launchd: launchd}
}

func (a *agent) Where() string {
	return filepath.Join(a.dir, Label+".plist")
}

// Install writes the job before it unloads the one installed before, so that a failure leaves the
// old server running.
func (a *agent) Install(ctx context.Context, server autostart.Server) error {
	if err := server.Check(); err != nil {
		return err //nolint:wrapcheck // already says what is wrong
	}
	// launchd opens the log before it runs the program, and creates no folder: without one, the
	// server would never start, and say why nowhere.
	if err := os.MkdirAll(filepath.Dir(server.Log()), 0o700); err != nil {
		return fmt.Errorf("create the folder of the log of the server: %w", err)
	}
	domain, err := a.launchd.Domain(ctx)
	if err != nil {
		return fmt.Errorf("find the session of the account: %w", err)
	}
	if err := a.write(encode(server, domain.Background)); err != nil {
		return err
	}
	// bootstrap refuses a label the session holds: the server installed before stops, and the new
	// job starts in its place.
	if err := a.launchd.Unload(ctx, Label); err != nil {
		return fmt.Errorf("stop the server installed before: %w", err)
	}
	if err := a.launchd.Load(ctx, domain, Label, a.Where()); err != nil {
		return fmt.Errorf("start the server: %w", err)
	}
	return nil
}

// write writes the property list beside its place first and then moves it there, so that launchd
// never reads half of it.
func (a *agent) write(data []byte) error {
	if err := os.MkdirAll(a.dir, 0o755); err != nil { //nolint:gosec // launchd reads the folder
		return fmt.Errorf("create %s: %w", a.dir, err)
	}
	tmp, err := os.CreateTemp(a.dir, "."+Label+"-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", a.Where(), err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// launchd refuses a job others may write; it holds no secret.
		err = os.Chmod(tmp.Name(), 0o644) //nolint:gosec // launchd reads it
	}
	if err == nil {
		err = os.Rename(tmp.Name(), a.Where())
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", a.Where(), err)
	}
	return nil
}

// Uninstall unloads the job from every domain of the account before it removes it, so that a
// failure leaves it installed rather than running with nothing that says so.
func (a *agent) Uninstall(ctx context.Context) error {
	if err := a.launchd.Unload(ctx, Label); err != nil {
		return fmt.Errorf("stop the server: %w", err)
	}
	if err := os.Remove(a.Where()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", a.Where(), err)
	}
	return nil
}

func (a *agent) State(ctx context.Context) (autostart.State, error) {
	job, err := a.launchd.Job(ctx, Label)
	if err != nil {
		return autostart.State{}, fmt.Errorf("look for the server in the session: %w", err)
	}
	state := autostart.State{
		Loaded: job.Loaded, Session: job.Domain.Name, Background: job.Domain.Background, Running: job.Running, PID: job.PID,
	}
	data, err := os.ReadFile(a.Where())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return state, nil
	case err != nil:
		return autostart.State{}, fmt.Errorf("read %s: %w", a.Where(), err)
	}
	server, err := decode(data)
	if err != nil {
		return autostart.State{}, fmt.Errorf("read %s: %w", a.Where(), err)
	}
	state.Installed, state.Server, state.Path = true, server, cmp.Or(server.Path, defaultPath)
	return state, nil
}
