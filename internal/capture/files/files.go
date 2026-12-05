// Package files keeps the queue of each session in a file of its own, under one folder: a header
// line, then the records appended one per line, each with its checksum. A lock on the folder
// serializes the hooks of every session and every process; each holds it for the few
// milliseconds of reading or writing a file, never while a record is sent.
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/internal/capture"
)

const (
	// suffix ends the name of the file of a queue, after the id of its session.
	suffix = ".queue"
	// lockName is the file of the lock of the folder, never removed: a lock on a file that can be
	// removed and made again would let two processes hold it at once.
	lockName = ".lock"
	// tempPrefix starts the name of a file being written, before it is renamed into place.
	tempPrefix = ".tmp-"
)

type files struct {
	dir string
}

// New returns the Queue whose files live in dir, made, for its owner alone, at the first record.
func New(dir string) capture.Queue {
	return &files{dir: dir}
}

func (f *files) Append(ctx context.Context, session string, record []byte) error {
	if err := check(ctx, session); err != nil {
		return err
	}
	if err := f.makeDir(); err != nil {
		return err
	}
	unlock, err := f.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	path := f.path(session)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0) //nolint:gosec // a file of the folder, named after a checked id
	if errors.Is(err, fs.ErrNotExist) {
		return f.write(path, header(rand.Text(), 0), [][]byte{line(record)})
	}
	if err != nil {
		return fmt.Errorf("open the queue of %s: %w", session, err)
	}
	defer func() { _ = file.Close() }()
	ok, err := headerReads(file)
	if err != nil {
		return fmt.Errorf("read the queue of %s: %w", session, err)
	}
	if !ok {
		data, err := io.ReadAll(file)
		if err != nil {
			return fmt.Errorf("read the queue of %s: %w", session, err)
		}
		saved := salvaged(parse(data))
		return f.write(path, header(saved.generation, 0), append(saved.lines, line(record)))
	}
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("read the queue of %s: %w", session, err)
	}
	end, err := completeEnd(file, info.Size())
	if err == nil && end < info.Size() {
		err = file.Truncate(end)
	}
	if err == nil {
		_, err = file.Write(append(line(record), '\n'))
	}
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		return fmt.Errorf("append to the queue of %s: %w", session, err)
	}
	return nil
}

// Pending gives each record of the batch, as its position, the count of the lines of the
// generation of the file up to its own, for Confirm to drop.
func (f *files) Pending(ctx context.Context, session string) (capture.Batch, error) {
	batch := capture.Batch{Session: session}
	if err := check(ctx, session); err != nil {
		return batch, err
	}
	unlock, err := f.lockIfAny(ctx)
	if err != nil || unlock == nil {
		return batch, err
	}
	defer unlock()
	q, err := f.load(session)
	if err != nil {
		return batch, err
	}
	batch.Generation = q.generation
	for _, r := range q.records {
		batch.Records = append(batch.Records, r.data)
		batch.Positions = append(batch.Positions, q.dropped+int64(r.line)+1)
	}
	return batch, nil
}

func check(ctx context.Context, session string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("queue: %w", err)
	}
	return capture.CheckSession(session)
}

// load reads the queue of session like read, and makes again under a new generation a file whose
// header does not read, with the records it holds, or removes it when it holds none.
func (f *files) load(session string) (queue, error) {
	q, err := f.read(session)
	if err != nil || !q.damaged {
		return q, err
	}
	q = salvaged(q)
	if len(q.records) == 0 {
		return q, f.remove(session)
	}
	return q, f.write(f.path(session), header(q.generation, 0), q.lines)
}

func (f *files) path(session string) string {
	return filepath.Join(f.dir, session+suffix)
}

// makeDir makes the folder for its owner alone, or keeps the one there to its owner, and syncs the
// parent of a folder it makes so that the folder of a first record survives a crash as much as
// the record.
func (f *files) makeDir() error {
	if info, err := os.Stat(f.dir); err == nil {
		if info.Mode().Perm() == 0o700 {
			return nil
		}
		if err := os.Chmod(f.dir, 0o700); err != nil { //nolint:gosec // a folder needs its execute bit
			return fmt.Errorf("keep the folder of the queues to its owner: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return fmt.Errorf("make the folder of the queues: %w", err)
	}
	return syncDir(filepath.Dir(f.dir))
}

// write writes a whole file at path, its header then its lines, each ended by a newline, through a
// file of its own renamed into place: a crash leaves the file at path as it was before, or as
// written, never in between.
func (f *files) write(path string, head []byte, lines [][]byte) error {
	temp, err := os.CreateTemp(f.dir, tempPrefix)
	if err != nil {
		return fmt.Errorf("write a queue: %w", err)
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	content := bytes.NewBuffer(head)
	for _, l := range lines {
		content.Write(l)
		content.WriteByte('\n')
	}
	_, err = temp.Write(content.Bytes())
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("write a queue: %w", err)
	}
	return syncDir(f.dir)
}

// syncDir flushes the entries of a folder: without it, a crash could lose a file renamed into it
// or bring back a file removed from it.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("open the folder of the queues: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync the folder of the queues: %w", err)
	}
	return nil
}
