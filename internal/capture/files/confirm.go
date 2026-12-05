package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/hubloo/remember/internal/capture"
)

// Confirm drops the lines up to that of the nth record of batch, counted from the start of the
// generation of the file rather than from its first line: another process that confirmed the
// same records first moved that start past them. A file made again since (its queue confirmed
// whole) has another generation, and holds none of the records of the batch.
func (f *files) Confirm(ctx context.Context, batch capture.Batch, n int) error {
	if err := check(ctx, batch.Session); err != nil {
		return err
	}
	if n < 0 || n > len(batch.Records) || len(batch.Positions) != len(batch.Records) || !increasing(batch.Positions) {
		return fmt.Errorf("confirm %d records of %s: %w", n, batch.Session, capture.ErrNotPending)
	}
	if n == 0 {
		return nil
	}
	unlock, err := f.lockIfAny(ctx)
	if err != nil || unlock == nil {
		return err
	}
	defer unlock()
	q, err := f.load(batch.Session)
	if err != nil {
		return err
	}
	upTo := batch.Positions[n-1]
	if q.generation != batch.Generation || upTo <= q.dropped {
		return nil
	}
	rest := q.lines[min(upTo-q.dropped, int64(len(q.lines))):]
	if !anyRecord(rest) {
		return f.remove(batch.Session)
	}
	return f.write(f.path(batch.Session), header(q.generation, upTo), rest)
}

// increasing reports whether positions are positions Pending gives: each past the one before, the
// first past zero. Others would drop records the batch does not hold.
func increasing(positions []int64) bool {
	last := int64(0)
	for _, p := range positions {
		if p <= last {
			return false
		}
		last = p
	}
	return true
}

// anyRecord reports whether one of lines is a record.
func anyRecord(lines [][]byte) bool {
	for _, l := range lines {
		if _, ok := unline(l); ok {
			return true
		}
	}
	return false
}

// remove removes the file of the queue of session, which holds nothing more to send.
func (f *files) remove(session string) error {
	if err := os.Remove(f.path(session)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the queue of %s: %w", session, err)
	}
	return syncDir(f.dir)
}
