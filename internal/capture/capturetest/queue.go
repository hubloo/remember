package capturetest

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture"
)

// session is the id of the session of most tests of the contract of the Queue, as an agent makes it.
const session = "0b7e2a52-9d1c-4f3e-8a6b-2c4d6e8f0a1b"

// RunQueue runs the contract against the Queues of the storages newStorage makes, each new and
// empty: the function it returns opens a Queue on that storage, as another process would.
func RunQueue(t *testing.T, newStorage func(t *testing.T) func() capture.Queue) {
	t.Helper()

	t.Run("has nothing pending without a queue", func(t *testing.T) {
		q := newStorage(t)()

		b := batch(t, q, session)

		assert.Equal(t, session, b.Session)
		assert.Empty(t, b.Records)
		assert.Empty(t, sessions(t, q))
	})

	t.Run("keeps the records of a session in order, whatever they hold", func(t *testing.T) {
		q := newStorage(t)()

		appendAll(t, q, session, "first", "of two\nlines", "", "\x00\xff")

		assert.Equal(t, []string{"first", "of two\nlines", "", "\x00\xff"}, pending(t, q, session))
	})

	t.Run("keeps the sessions apart", func(t *testing.T) {
		q := newStorage(t)()

		appendAll(t, q, "a", "of a")
		appendAll(t, q, "b", "of b")

		assert.Equal(t, []string{"of a"}, pending(t, q, "a"))
		assert.Equal(t, []string{"of b"}, pending(t, q, "b"))
	})

	t.Run("lists the sessions with pending records, in order", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, "b", "record")
		appendAll(t, q, "a.1", "record")
		appendAll(t, q, "a", "record")

		assert.Equal(t, []string{"a", "a.1", "b"}, sessions(t, q))
	})

	t.Run("keeps the records for the other queues of its storage", func(t *testing.T) {
		open := newStorage(t)
		appendAll(t, open(), session, "first")
		appendAll(t, open(), session, "second")

		assert.Equal(t, []string{"first", "second"}, pending(t, open(), session))
		assert.Equal(t, []string{session}, sessions(t, open()))
	})

	t.Run("drops the first records the server confirmed", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "first", "second", "third")

		confirm(t, q, batch(t, q, session), 2)

		assert.Equal(t, []string{"third"}, pending(t, q, session))
	})

	t.Run("removes a queue confirmed whole", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "first", "second")
		appendAll(t, q, "other", "record")

		confirm(t, q, batch(t, q, session), 2)

		assert.Empty(t, pending(t, q, session))
		assert.Equal(t, []string{"other"}, sessions(t, q))
	})

	t.Run("keeps the records appended since the batch", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "first", "second")
		b := batch(t, q, session)
		appendAll(t, q, session, "third")

		confirm(t, q, b, 2)

		assert.Equal(t, []string{"third"}, pending(t, q, session))
	})

	t.Run("drops once what is confirmed twice", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "first", "second", "third")
		b := batch(t, q, session)

		confirm(t, q, b, 1)
		confirm(t, q, b, 1)
		confirm(t, q, b, 2)

		assert.Equal(t, []string{"third"}, pending(t, q, session))
	})

	t.Run("confirms a batch through another queue of its storage", func(t *testing.T) {
		open := newStorage(t)
		appendAll(t, open(), session, "first", "second")

		confirm(t, open(), batch(t, open(), session), 1)

		assert.Equal(t, []string{"second"}, pending(t, open(), session))
	})

	t.Run("drops nothing another queue confirmed first", func(t *testing.T) {
		open := newStorage(t)
		first, second := open(), open()
		appendAll(t, first, session, "a", "b", "c")
		ofFirst, ofSecond := batch(t, first, session), batch(t, second, session)

		confirm(t, second, ofSecond, 2)
		appendAll(t, second, session, "d")
		confirm(t, first, ofFirst, 2)

		assert.Equal(t, []string{"c", "d"}, pending(t, first, session))
	})

	t.Run("drops nothing of a queue made again", func(t *testing.T) {
		open := newStorage(t)
		first, second := open(), open()
		appendAll(t, first, session, "a", "b")
		ofFirst, ofSecond := batch(t, first, session), batch(t, second, session)
		confirm(t, second, ofSecond, 2)
		appendAll(t, second, session, "c", "d")

		confirm(t, first, ofFirst, 2)

		assert.Equal(t, []string{"c", "d"}, pending(t, first, session))
	})

	t.Run("refuses to confirm more than the batch holds", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "first", "second")
		b := batch(t, q, session)

		require.ErrorIs(t, q.Confirm(t.Context(), b, 3), capture.ErrNotPending)
		require.ErrorIs(t, q.Confirm(t.Context(), b, -1), capture.ErrNotPending)
		require.ErrorIs(t, q.Confirm(t.Context(), capture.Batch{Session: session}, 1), capture.ErrNotPending)
		confirm(t, q, b, 0)

		assert.Equal(t, []string{"first", "second"}, pending(t, q, session))
	})

	t.Run("refuses a session that cannot name a queue", func(t *testing.T) {
		q := newStorage(t)()

		require.ErrorIs(t, q.Append(t.Context(), "../outside", []byte("record")), capture.ErrInvalidSession)
		_, err := q.Pending(t.Context(), "a/b")
		require.ErrorIs(t, err, capture.ErrInvalidSession)
		require.ErrorIs(t, q.Confirm(t.Context(), capture.Batch{}, 0), capture.ErrInvalidSession)
		assert.Empty(t, sessions(t, q))
	})

	t.Run("stops with its context", func(t *testing.T) {
		q := newStorage(t)()
		appendAll(t, q, session, "record")
		b := batch(t, q, session)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		require.ErrorIs(t, q.Append(ctx, session, []byte("record")), context.Canceled)
		_, err := q.Pending(ctx, session)
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, q.Confirm(ctx, b, 1), context.Canceled)
		_, err = q.Sessions(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, []string{"record"}, pending(t, q, session))
	})

	t.Run("keeps every record of queues appending at once", func(t *testing.T) {
		open := newStorage(t)
		const writers, each = 8, 5
		var wg sync.WaitGroup
		errs := make([]error, writers*each)
		for w := range writers {
			wg.Go(func() {
				q := open()
				for i := range each {
					errs[w*each+i] = q.Append(t.Context(), session, fmt.Appendf(nil, "%d-%d", w, i))
				}
			})
		}
		wg.Wait()

		for _, err := range errs {
			require.NoError(t, err)
		}
		EveryRecordOnceInOrder(t, pending(t, open(), session), writers, each)
	})
}

// EveryRecordOnceInOrder checks that records holds the records "w-i" of each of writers, i from 0
// to each, every one once, those of a writer in the order it appended them.
func EveryRecordOnceInOrder(t *testing.T, records []string, writers, each int) {
	t.Helper()
	require.Len(t, records, writers*each)
	next := make([]int, writers)
	for _, r := range records {
		var w, i int
		_, err := fmt.Sscanf(r, "%d-%d", &w, &i)
		require.NoError(t, err, r)
		require.Less(t, w, writers, r)
		assert.Equal(t, next[w], i, r)
		next[w]++
	}
}

func appendAll(t *testing.T, q capture.Queue, session string, records ...string) {
	t.Helper()
	for _, r := range records {
		require.NoError(t, q.Append(t.Context(), session, []byte(r)))
	}
}

func batch(t *testing.T, q capture.Queue, session string) capture.Batch {
	t.Helper()
	b, err := q.Pending(t.Context(), session)
	require.NoError(t, err)
	return b
}

func pending(t *testing.T, q capture.Queue, session string) []string {
	t.Helper()
	records := batch(t, q, session).Records
	texts := make([]string, len(records))
	for i, r := range records {
		texts[i] = string(r)
	}
	return texts
}

func confirm(t *testing.T, q capture.Queue, b capture.Batch, n int) {
	t.Helper()
	require.NoError(t, q.Confirm(t.Context(), b, n))
}

func sessions(t *testing.T, q capture.Queue) []string {
	t.Helper()
	sessions, err := q.Sessions(t.Context())
	require.NoError(t, err)
	return sessions
}
