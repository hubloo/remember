package capture

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

var (
	// ErrInvalidSession is returned for a session whose id cannot name a queue (CheckSession).
	ErrInvalidSession = errors.New("INVALID_SESSION")
	// ErrNotPending is returned by Confirm for more records than its batch holds, or for a batch
	// whose positions do not match its records, one each, in the order of the queue.
	ErrNotPending = errors.New("NOT_PENDING")
)

// Queue keeps the records of each session of the machine, in order, until the server confirms
// them: a send that fails leaves them all, for any later hook of any session to send again. A
// record is opaque bytes. The hooks of several sessions run at once, each in a process of its
// own: every method is safe across processes as well as goroutines, and waits for another only
// as long as its context lets it.
type Queue interface {
	// Append adds record at the end of the queue of session, made when the session has none. Once
	// it returns, the record survives a crash of the process or of the machine.
	Append(ctx context.Context, session string, record []byte) error
	// Pending returns the records of session the server has not confirmed yet, oldest first, in a
	// Batch for Confirm; a batch without records for a session without a queue.
	Pending(ctx context.Context, session string) (Batch, error)
	// Confirm drops the first n records of batch, which the server confirmed, and removes the
	// queue once it holds nothing more. A record confirmed meanwhile, through another batch or by
	// another process, is not dropped twice, nor is one appended since the batch was read: n
	// counts records of the batch, never those that follow them. More than the batch holds is
	// refused with ErrNotPending.
	Confirm(ctx context.Context, batch Batch, n int) error
	// Sessions lists the sessions whose queue holds records not confirmed yet, by their ids in
	// order.
	Sessions(ctx context.Context) ([]string, error)
}

// Batch is what Pending read of the queue of a session: its records, and where they lie in the
// queue for Confirm to drop them. The Queue keeps nothing of it, so that any Queue on the same
// storage, in any process, confirms it.
type Batch struct {
	// Session is the id of the session.
	Session string
	// Records are the records, oldest first.
	Records [][]byte
	// Generation names the queue the records were read from: a queue confirmed whole and made
	// again has another, and holds none of them.
	Generation string
	// Positions holds the place of each record in its generation, which only the implementation
	// of the Queue reads.
	Positions []int64
}

// sessionID is what an id of a session holds, which the agents make as UUIDs: a queue names its
// storage after it, so it never names anything outside.
var sessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// CheckSession returns ErrInvalidSession when session cannot be the id of a session: empty,
// longer than 128 bytes, not starting with a letter or a digit, or with characters other than
// letters, digits, dots, dashes and underscores.
func CheckSession(session string) error {
	if !sessionID.MatchString(session) {
		return fmt.Errorf("%q: %w", session, ErrInvalidSession)
	}
	return nil
}
