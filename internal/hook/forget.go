package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hubloo/remember/internal/config"
)

// forgottenFile is the file of the client that keeps the tombstones of the records struck from this
// machine.
const forgottenFile = "forgotten"

// tombstoneLife is how long the machine keeps the tombstone of a record it struck: well past the
// budget of any hook, the longest a hook holds an answer the server began before the forget, unless
// the machine sleeps in the middle of it.
const tombstoneLife = time.Hour

// maxForgotten bounds what is read of the tombstones: a few dozen bytes each, for the records
// forgotten within tombstoneLife.
const maxForgotten = 1 << 20

// tombstones are the records struck from this machine within tombstoneLife, each with when it was
// struck, on the clock of the machine.
type tombstones map[uint64]time.Time

// holds says whether t holds the tombstone of the record id.
func (t tombstones) holds(id uint64) bool {
	_, ok := t[id]
	return ok
}

// ForgetRecord strikes the record id out of every copy the hooks of home keep, whatever the server
// answered: it records its tombstone and strikes it out of the recaps of the projects, under the
// lock of their folder, so that no start of a session prints it; then out of the answers of the
// recalls the states of the sessions keep, under the lock of theirs, so that no action of this
// machine delivers it, an answer left without an item an empty one. An answer the server began
// before the forget and that a hook receives after it loses the record by its tombstone, as the
// hook keeps or prints it.
func ForgetRecord(ctx context.Context, home config.Home, id uint64) error {
	return New(Parts{Home: home}).forget(ctx, id)
}

// forget strikes the record id out of every copy of the machine: the tombstone first, which the
// hooks that keep an answer in a state read under the lock of the states, so that an answer kept
// after the strike of the states loses the record too.
func (h *Hooks) forget(ctx context.Context, id uint64) error {
	recaps := h.forgetInRecaps(ctx, id)
	states := h.forgetInStates(ctx, id)
	return errors.Join(recaps, states)
}

// readTombstones returns the tombstones of the records struck within tombstoneLife; none when the
// machine keeps none, or keeps a file of them that does not read and was written longer ago than
// that, whose tombstones would all have gone.
func (h *Hooks) readTombstones() (tombstones, error) {
	data, err := readLimited(h.forgotten, maxForgotten)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	now := h.now()
	var t tombstones
	if err := json.Unmarshal(data, &t); err != nil {
		if info, statErr := os.Stat(h.forgotten); statErr == nil && now.Sub(info.ModTime()) >= tombstoneLife {
			return nil, nil
		}
		return nil, fmt.Errorf("read the records forgotten: %w", err)
	}
	for id, at := range t {
		if now.Sub(at).Abs() >= tombstoneLife {
			delete(t, id)
		}
	}
	return t, nil
}

// bury records the tombstone of the record id, the lock of the recaps held, and lets go of those
// past tombstoneLife. Tombstones that do not read give way to this one.
func (h *Hooks) bury(id uint64) error {
	t, err := h.readTombstones()
	if err != nil || t == nil {
		t = tombstones{}
	}
	t[id] = h.now()
	data, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("write the records forgotten: %w", err)
	}
	return writePrivate(h.forgotten, data)
}
