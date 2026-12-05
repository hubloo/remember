package knowledge

import (
	"context"
	"fmt"
	"sync"
)

// turns runs the work of each person one at a time, and the work of different people side by
// side: the merges of a person, so that two copies of a fact never both pass for new, and the
// rewrites of a person, so that two rewrites of one record never each write it from the text the
// other had not rewritten yet.
type turns struct {
	mu sync.Mutex
	// of holds the turn of each person someone holds or waits for, and no other.
	of map[int64]*turn
}

// turn is the turn of one person.
type turn struct {
	// free holds a token while no one holds the turn.
	free chan struct{}
	// users counts those who hold the turn or wait for it.
	users int
}

func newTurns() *turns {
	return &turns{of: map[int64]*turn{}}
}

// take waits for the turn of person, or for the end of ctx, and returns the function that gives it
// back.
func (t *turns) take(ctx context.Context, person int64) (func(), error) {
	t.mu.Lock()
	tr, ok := t.of[person]
	if !ok {
		tr = &turn{free: make(chan struct{}, 1)}
		tr.free <- struct{}{}
		t.of[person] = tr
	}
	tr.users++
	t.mu.Unlock()
	select {
	case <-tr.free:
		return func() {
			tr.free <- struct{}{}
			t.leave(person, tr)
		}, nil
	case <-ctx.Done():
		t.leave(person, tr)
		return nil, fmt.Errorf("wait for the turn of a person: %w", ctx.Err())
	}
}

// leave counts out one user of the turn tr of person, and forgets the turn once no one uses it.
func (t *turns) leave(person int64, tr *turn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tr.users--
	if tr.users == 0 {
		delete(t.of, person)
	}
}
