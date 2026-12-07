package hook

import (
	"context"
	"errors"
	"fmt"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The limits of a request of turns (docs/api.md), with room for what its encoding adds.
const (
	maxBatchTurns = 100
	maxBatch      = 4<<20 - 64<<10
)

var (
	// errUnsettled is returned for a request of turns whose first turn the server neither accepted
	// nor refused: sending it again at once would change nothing.
	errUnsettled = errors.New("UNSETTLED")
	// errLocal is returned for a queue the machine could not read or confirm: the server, and the
	// queues of the other sessions, are not to blame.
	errLocal = errors.New("LOCAL_QUEUE")
)

// tally counts what the sending of the queues did, for the log.
type tally struct {
	accepted, refused, ended, unread int
	// answered says that the server answered a request of the sending without failing it.
	answered bool
}

// send sends the queue of first, then the queues the other sessions of the machine left, each up to
// the end of its session, until ctx ends or the server fails: a queue the machine cannot read is
// passed over for the next. It returns whether the server answered a request of the sending.
func (h *Hooks) send(ctx context.Context, r *run, first string) bool {
	if ctx.Err() != nil {
		return false
	}
	sessions, err := h.queue.Sessions(ctx)
	if err != nil {
		r.warn(err, "list the queues")
	}
	order := []string{first}
	for _, s := range sessions {
		if s != first {
			order = append(order, s)
		}
	}
	var t tally
	for _, session := range order {
		err := h.sendQueue(ctx, session, &t)
		if err == nil {
			continue
		}
		r.log.Warn().Err(err).Str("queue", session).Msg("send the queue")
		if ctx.Err() != nil || !errors.Is(err, errUnsettled) && !errors.Is(err, errLocal) {
			break
		}
	}
	r.note(func(c zerolog.Context) zerolog.Context {
		return c.Int("accepted", t.accepted).Int("refused", t.refused).Int("ended", t.ended).Int("unread", t.unread)
	})
	return t.answered
}

// sendQueue sends the records of the queue of session, oldest first, and confirms those the server
// settled, until the queue is empty.
func (h *Hooks) sendQueue(ctx context.Context, session string, t *tally) error {
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("send the queue: %w", err)
		}
		batch, err := h.queue.Pending(ctx, session)
		if err != nil {
			return fmt.Errorf("%w: read the queue: %w", errLocal, err)
		}
		if len(batch.Records) == 0 {
			return nil
		}
		records := make([]record, len(batch.Records))
		for i, data := range batch.Records {
			records[i] = decode(data)
		}
		n, err := h.sendHead(ctx, records, t)
		if err != nil {
			return err
		}
		if err := h.queue.Confirm(ctx, batch, n); err != nil {
			return fmt.Errorf("%w: confirm the queue: %w", errLocal, err)
		}
	}
}

// sendHead sends the records at the head of a queue: the end of its session when it comes first,
// else the turns before the next end, as many as a request takes. It returns how many records of
// the head the server settled, which leave the queue; a record this version cannot read leaves it
// unsent.
func (h *Hooks) sendHead(ctx context.Context, records []record, t *tally) (int, error) {
	head := records[0]
	switch {
	case head.end != nil:
		_, err := h.server.EndSession(ctx, head.end)
		if err != nil && !errors.Is(err, client.ErrInvalidArgument) {
			return 0, fmt.Errorf("end the session: %w", err)
		}
		t.answered = t.answered || err == nil
		t.ended++
		return 1, nil
	case head.turn == nil:
		t.unread++
		return 1, nil
	}
	batch := records[:1]
	total := head.size
	for _, next := range records[1:] {
		if next.turn == nil || len(batch) == maxBatchTurns || total+next.size > maxBatch {
			break
		}
		batch = records[:len(batch)+1]
		total += next.size
	}
	return h.submit(ctx, batch, t)
}

// submit sends the turns of batch, and returns how many of its first turns the server settled. A
// request the server refuses whole, or the client cannot send, is sent again in halves, and a turn
// refused alone leaves the queue: a queue never stays blocked.
func (h *Hooks) submit(ctx context.Context, batch []record, t *tally) (int, error) {
	for {
		answer, err := h.server.SubmitTurns(ctx, &rememberv1.SubmitTurnsRequest{Turns: lastOfEach(batch)})
		if err == nil {
			t.answered = true
			return settled(batch, answer, t)
		}
		if !refusedWhole(err) {
			return 0, fmt.Errorf("submit the turns: %w", err)
		}
		if len(batch) == 1 {
			t.refused++
			return 1, nil
		}
		batch = batch[:len(batch)/2]
	}
}

// refusedWhole says whether err refuses a request of turns for what it holds, which a smaller one
// may not.
func refusedWhole(err error) bool {
	return errors.Is(err, client.ErrPayloadTooLarge) || errors.Is(err, client.ErrInvalidArgument) || errors.Is(err, client.ErrInvalidTurn)
}

// key names a turn.
type key struct {
	session string
	turn    uint32
}

func keyOf(session string, turn uint32) key {
	return key{session: session, turn: turn}
}

// lastOfEach returns the turns of batch, the last trace of each turn alone: a turn the agent went
// on with after its end was queued again, and its last trace replaces the earlier ones, which the
// server would keep otherwise.
func lastOfEach(batch []record) []*rememberv1.TurnTrace {
	last := map[key]int{}
	for i, r := range batch {
		last[keyOf(r.turn.GetSessionId(), r.turn.GetTurnIndex())] = i
	}
	turns := make([]*rememberv1.TurnTrace, 0, len(last))
	for i, r := range batch {
		if last[keyOf(r.turn.GetSessionId(), r.turn.GetTurnIndex())] == i {
			turns = append(turns, r.turn)
		}
	}
	return turns
}

// settled returns how many of the first turns of batch the server accepted or refused for good.
func settled(batch []record, answer *rememberv1.SubmitTurnsResponse, t *tally) (int, error) {
	accepted, refused := map[key]bool{}, map[key]bool{}
	for _, k := range answer.GetAccepted() {
		accepted[keyOf(k.GetSessionId(), k.GetTurnIndex())] = true
	}
	for _, r := range answer.GetRefused() {
		refused[keyOf(r.GetTurn().GetSessionId(), r.GetTurn().GetTurnIndex())] = true
	}
	n := 0
	for _, r := range batch {
		k := keyOf(r.turn.GetSessionId(), r.turn.GetTurnIndex())
		switch {
		case accepted[k]:
			t.accepted++
		case refused[k]:
			t.refused++
		default:
			if n == 0 {
				return 0, errUnsettled
			}
			return n, nil
		}
		n++
	}
	return n, nil
}
