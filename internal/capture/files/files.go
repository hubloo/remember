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
	"syscall"

	"github.com/rs/zerolog"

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

// DefaultLimit is the size a file of a queue does not exceed when New is given none: records of
// several hours of a busy session, when the server cannot be reached for that long.
const DefaultLimit = 64 << 20

type files struct {
	dir   string
	limit int64
	log   zerolog.Logger
}

// New returns the Queue whose files live in dir, made, for its owner alone, at the first record.
// A file does not exceed limit bytes, DefaultLimit when limit is not positive: past it, an append
// drops the oldest records of the file, and log says how many, never what they held.
func New(dir string, limit int64, log zerolog.Logger) capture.Queue {
	if limit <= 0 {
		limit = DefaultLimit
	}
	return &files{dir: dir, limit: limit, log: log}
}

// Append drops a record whose line would not fit the limit even alone, rather than every record
// of its file: it returns nil, the record being lost as the oldest records of a full queue are.
func (f *files) Append(ctx context.Context, session string, record []byte) error {
	if err := check(ctx, session); err != nil {
		return err
	}
	l := line(record)
	if headLimit+int64(len(l))+1 > f.limit {
		f.log.Warn().Str("session", session).Int("records", 1).Msg("dropped a record larger than the limit of its queue")
		return nil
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
	file, err := openRegular(path, os.O_RDWR|os.O_APPEND, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return f.write(path, header(rand.Text(), 0), [][]byte{l})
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
		return f.rewrite(session, salvaged(parse(data)), l)
	}
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("read the queue of %s: %w", session, err)
	}
	end, err := completeEnd(file, info.Size())
	if err == nil && end+int64(len(l))+1 > f.limit {
		q, err := f.read(session)
		if err != nil {
			return err
		}
		return f.rewrite(session, q, l)
	}
	if err == nil && end < info.Size() {
		err = file.Truncate(end)
	}
	if err == nil {
		_, err = file.Write(append(l, '\n'))
	}
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		return fmt.Errorf("append to the queue of %s: %w", session, err)
	}
	return nil
}

// rewrite writes again the file of session with the lines of q then l. When they exceed the limit,
// it first drops the oldest lines of q down to three quarters of the limit, so that the appends
// that follow write a line rather than the whole file again, and adds them to the count of the
// lines of its generation dropped, so that a batch read before confirms the right records still.
func (f *files) rewrite(session string, q queue, l []byte) error {
	size := headLimit + int64(len(l)) + 1
	for _, x := range q.lines {
		size += int64(len(x)) + 1
	}
	shed := 0
	if size > f.limit {
		for shed < len(q.lines) && size > f.limit-f.limit/4 {
			size -= int64(len(q.lines[shed])) + 1
			shed++
		}
	}
	if dropped := countRecords(q.records, shed); dropped > 0 {
		f.log.Warn().Str("session", session).Int("records", dropped).Msg("dropped the oldest records of a queue past its limit")
	}
	return f.write(f.path(session), header(q.generation, q.dropped+int64(shed)), append(q.lines[shed:], l))
}

// countRecords returns the count of the records among the first n lines.
func countRecords(records []record, n int) int {
	count := 0
	for _, r := range records {
		if r.line < n {
			count++
		}
	}
	return count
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

// errLink refuses a symbolic link where the queue keeps its folder or one of its files: the
// records would go where it points, a file or a folder the queue does not own.
var errLink = errors.New("a symbolic link")

// errNotRegular refuses what is no regular file where the queue keeps one: a FIFO would block the
// hook that reads it.
var errNotRegular = errors.New("not a regular file")

// makeDir makes the folder for its owner alone, or keeps the one there to its owner, and syncs the
// parent of a folder it makes so that the folder of a first record survives a crash as much as
// the record. It refuses a symbolic link in place of the folder, rather than change the rights of
// the folder it points to and write the records there.
func (f *files) makeDir() error {
	dir, err := os.OpenFile(f.dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		defer func() { _ = dir.Close() }()
		return keepToOwner(dir)
	}
	if info, err := os.Lstat(f.dir); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("keep the folder of the queues to its owner: %w", errLink)
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return fmt.Errorf("make the folder of the queues: %w", err)
	}
	return syncDir(filepath.Dir(f.dir))
}

// keepToOwner gives the folder dir, open, to its owner alone, through its descriptor: a link put
// in place of its name meanwhile is not followed.
func keepToOwner(dir *os.File) error {
	info, err := dir.Stat()
	if err != nil {
		return fmt.Errorf("keep the folder of the queues to its owner: %w", err)
	}
	if info.Mode().Perm() == 0o700 {
		return nil
	}
	if err := dir.Chmod(0o700); err != nil {
		return fmt.Errorf("keep the folder of the queues to its owner: %w", err)
	}
	return nil
}

// openRegular opens the file at path with flag, without following a symbolic link (errLink) and
// without blocking on a FIFO, and refuses what is no regular file (errNotRegular).
func openRegular(path string, flag int, perm fs.FileMode) (*os.File, error) {
	file, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, perm) //nolint:gosec // a file of the folder of the queues
	if errors.Is(err, syscall.ELOOP) {
		err = errLink
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	return file, nil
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
