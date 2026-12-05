package files

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// Sessions also clears what is not worth keeping: a file whose records were all lost to a crash,
// a file a crash left half written before its rename. It reads each file only up to its first
// record, the first line too when it is no header.
func (f *files) Sessions(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("queue: %w", err)
	}
	unlock, err := f.lockIfAny(ctx)
	if err != nil || unlock == nil {
		return nil, err
	}
	defer unlock()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return nil, fmt.Errorf("list the queues: %w", err)
	}
	var sessions []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, tempPrefix) {
			if err := os.Remove(filepath.Join(f.dir, name)); err != nil {
				return nil, fmt.Errorf("remove a queue left half written: %w", err)
			}
			continue
		}
		session, ok := strings.CutSuffix(name, suffix)
		if !ok || capture.CheckSession(session) != nil || !e.Type().IsRegular() {
			continue
		}
		has, err := f.hasRecord(session)
		if err != nil {
			return nil, err
		}
		if !has {
			if err := f.remove(session); err != nil {
				return nil, err
			}
			continue
		}
		sessions = append(sessions, session)
	}
	slices.Sort(sessions)
	return sessions, nil
}

// hasRecord reports whether the file of session holds a record, reading it only up to the first.
func (f *files) hasRecord(session string) (bool, error) {
	file, err := openRegular(f.path(session), os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the queue of %s: %w", session, err)
	}
	defer func() { _ = file.Close() }()
	r := bufio.NewReader(file)
	for first := true; ; first = false {
		l, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("read the queue of %s: %w", session, err)
		}
		l = l[:len(l)-1]
		if _, _, ok := readHeader(l); first && ok {
			continue
		}
		if _, ok := unline(l); ok {
			return true, nil
		}
	}
}
