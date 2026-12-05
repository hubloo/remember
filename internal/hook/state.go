package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hubloo/remember/internal/project"
)

// maxState bounds what is read of the state of a session: it holds a few hundred bytes, and the
// answers of its recalls, at most three, each written in maxKeptAnswer at most.
const maxState = 64 << 10

// lockRetry is how long lock waits before it tries again to take the lock another hook holds,
// for the few milliseconds of reading or writing a state.
const lockRetry = 2 * time.Millisecond

// lockFile is the lock of the folder of the states, never removed: a lock on a file that can be
// removed and made again would let two processes hold it at once.
const lockFile = ".lock"

// state is what the hooks of a session leave for its next ones: the project of its folder, the
// last turn its user started and the last one queued, and the recalls still to deliver.
type state struct {
	// Folder is the folder Project was read from.
	Folder  string           `json:"folder,omitempty"`
	Project *project.Project `json:"project,omitempty"`
	// Turn is the index of the last turn of the session a hook saw, Queued that of the last one
	// queued: a turn the user interrupted ends without the hook that queues it.
	Turn   int `json:"turn,omitempty"`
	Queued int `json:"queued,omitempty"`
	// Recalls are the turns whose recall was started and is not delivered yet, oldest first.
	Recalls []pendingRecall `json:"recalls,omitempty"`
	// Delivered is the last turn whose recall an action delivered.
	Delivered int `json:"delivered,omitempty"`
}

// pendingRecall is a recall started and not delivered yet.
type pendingRecall struct {
	Turn int `json:"turn"`
	// Misses counts the questions the server did not answer.
	Misses int `json:"misses,omitempty"`
	// Far says that the server took longer to start the recall than an action may wait for it to
	// answer: the actions leave the questions to the hook of the message, which watches it.
	Far bool `json:"far,omitempty"`
	// Answer is the answer of the server once the recall is no longer pending, as the hook that
	// watches it received it, for an action to deliver with no call of its own: a
	// GetRecallResponse in protojson.
	Answer json.RawMessage `json:"answer,omitempty"`
}

// statePath is the file of the state of session, an id capture.CheckSession accepted.
func (h *Hooks) statePath(session string) string {
	return filepath.Join(h.sessions, session+".json")
}

// readState returns the state of session, empty for a session without one, or whose file does
// not read: a state lost costs a recall at most.
func (h *Hooks) readState(session string) (state, error) {
	data, err := readLimited(h.statePath(session), maxState)
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("read the state of the session: %w", err)
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return state{}, nil //nolint:nilerr // a state that does not read is none
	}
	return s, nil
}

// updateState changes the state of session with change, under the lock of the folder, so that the
// hooks of a session that run at once each see what the others wrote. change returns false to
// leave the state as it was.
func (h *Hooks) updateState(ctx context.Context, session string, change func(s *state) bool) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("update the state of the session: %w", err)
	}
	if err := makePrivateDir(h.sessions); err != nil {
		return err
	}
	unlock, err := lock(ctx, filepath.Join(h.sessions, lockFile))
	if err != nil {
		return err
	}
	defer unlock()
	return h.changeState(session, change)
}

// changeState changes the state of session with change, the lock of the folder held.
func (h *Hooks) changeState(session string, change func(s *state) bool) error {
	s, err := h.readState(session)
	if err != nil {
		return err
	}
	if !change(&s) {
		return nil
	}
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("write the state of the session: %w", err)
	}
	return writePrivate(h.statePath(session), data)
}

// removeState forgets the state of session, once it ended, under the lock of the folder: a hook
// that changes it at once writes it whole before, or finds it gone. It waits for the lock past the
// budget of its hook, as a turn is queued: a state left behind would outlive its session.
func (h *Hooks) removeState(ctx context.Context, session string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appendBudget)
	defer cancel()
	unlock, err := lock(ctx, filepath.Join(h.sessions, lockFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(h.statePath(session)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the state of the session: %w", err)
	}
	return nil
}

// The states the start of a session forgets: those of the sessions no hook touched for staleState,
// such as one that crashed before its end, at most maxSwept at a start, so that the folder never
// grows without end and a start never spends long on it.
const (
	staleState = 7 * 24 * time.Hour
	maxSwept   = 100
)

// userID returns the user the hooks run as, the one whose states they forget.
var userID = os.Getuid

// sweepStates forgets the states of the sessions no hook touched for staleState, but the state of
// session: the regular files of the user alone, never a link, at most maxSwept. It returns how
// many it forgot.
func (h *Hooks) sweepStates(ctx context.Context, session string) (int, error) {
	entries, err := os.ReadDir(h.sessions)
	if err != nil {
		return 0, ignoreMissing(err)
	}
	unlock, err := lock(ctx, filepath.Join(h.sessions, lockFile))
	if err != nil {
		return 0, err
	}
	defer unlock()
	before := h.now().Add(-staleState)
	forgot := 0
	for _, e := range entries {
		if forgot == maxSwept || ctx.Err() != nil {
			break
		}
		name := e.Name()
		if !e.Type().IsRegular() || name == session+".json" || (filepath.Ext(name) != ".json" && !strings.HasPrefix(name, tempPrefix)) {
			continue
		}
		path := filepath.Join(h.sessions, name)
		info, err := os.Lstat(path)
		if err != nil || !stale(info, before) {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return forgot, fmt.Errorf("forget a state: %w", err)
		}
		forgot++
	}
	return forgot, nil
}

// stale says whether info is that of a regular file of the user changed last before before.
func stale(info fs.FileInfo, before time.Time) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && int64(st.Uid) == int64(userID()) && info.ModTime().Before(before)
}

// lock takes the lock of path, made when missing, and returns its release. The kernel releases it
// when the process dies. It is tried without blocking, and tried again until ctx ends: a process
// blocked in the kernel would not hear its context.
func lock(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // a file of the folder of the client
	if err != nil {
		return nil, fmt.Errorf("open the lock: %w", err)
	}
	fd := int(f.Fd()) //nolint:gosec // a descriptor fits an int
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
		_ = f.Close()
		return nil, fmt.Errorf("take the lock: %w", err)
	}
	return func() { _ = f.Close() }, nil
}
