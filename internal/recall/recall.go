// Package recall runs the recall of a message (docs/memory.md): while the agent starts on it, the
// fast model rewrites the message into searches, the hybrid search of internal/search finds the
// candidates in the scope CURRENT, and the strong model picks 0 to 3 of them, each with what it
// changes for the message.
//
// A recall lives in the memory of the server alone, under its person, session and turn, until it
// is Keep old: a server that restarts knows none started before. The messages it holds are kept
// only until it is done, and never logged. Recalls implements the Dropper of internal/knowledge, so
// that a recall kept drops a forgotten record. It owns no table and provides no work in the
// background: each recall runs as it starts, under the bounds of the model calls, first of all.
package recall

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// ErrInvalidRecall is returned for the recall of a message that is not valid as it is.
var ErrInvalidRecall = errors.New("INVALID_RECALL")

const (
	// Keep is how long a recall is kept once started, answered or not.
	Keep = time.Hour
	// Queries is how many search queries the rewriter writes at most.
	Queries = 3
	// Candidates is how many records of the search the selector sees at most.
	Candidates = 8
	// Picks is how many records the selector picks at most.
	Picks = 3
	// Recent is how far back the records of the session of the message are left out of its
	// recall: the agent has them in its context.
	Recent = 3 * time.Hour
	// SessionSoFar is how many earlier messages of the session the recall reads at most.
	SessionSoFar = 5
)

// State is where the recall of a turn stands.
type State string

const (
	// StatePending is a recall at work: the agent asks again at its next action.
	StatePending State = "pending"
	// StateReady is a recall whose items are ready for the agent.
	StateReady State = "ready"
	// StateEmpty is a recall that found nothing that changes what the agent should do.
	StateEmpty State = "empty"
	// StateFailed is a recall that failed: a model failed, or answered outside its schema.
	StateFailed State = "failed"
	// StateNotFound is a recall never started, Keep old, or started before the server
	// restarted.
	StateNotFound State = "not-found"
)

// Delivered tells whether s is an answer the machine delivers to the agent, after which it stops
// asking.
func (s State) Delivered() bool {
	return s == StateReady || s == StateEmpty || s == StateFailed
}

// Key names the recall of a turn of a person: the identifier the agent gives its session and the
// place of the turn in it.
type Key struct {
	// Session is the identifier the agent gives the session.
	Session string
	// Turn is the place of the turn in its session, from 1.
	Turn int
}

// Message is the message of a turn to recall the memory for.
type Message struct {
	// Session is the session of the turn.
	Session records.SessionKey
	// Turn is the place of the turn in its session, from 1.
	Turn int
	// Project is the project the session works in; the zero Project for none.
	Project project.Project
	// Text is the message of the user.
	Text string
	// Previous is the last answer of the agent before it; empty for the first turn.
	Previous string
	// SessionSoFar are the earlier messages of the user in the session, oldest first: the last
	// SessionSoFar alone are read.
	SessionSoFar []string
}

// Key returns the key of the recall of m.
func (m Message) Key() Key {
	return Key{Session: m.Session.ID, Turn: m.Turn}
}

// Validate returns ErrInvalidRecall for a message without its session, the agent of its session,
// its turn or its text.
func (m Message) Validate() error {
	switch {
	case strings.TrimSpace(m.Session.ID) == "":
		return fmt.Errorf("%w: the message has no session", ErrInvalidRecall)
	case strings.TrimSpace(m.Session.Agent) == "":
		return fmt.Errorf("%w: the session of the message names no agent", ErrInvalidRecall)
	case m.Turn < 1:
		return fmt.Errorf("%w: the turn index %d is below 1", ErrInvalidRecall, m.Turn)
	case strings.TrimSpace(m.Text) == "":
		return fmt.Errorf("%w: the message is empty", ErrInvalidRecall)
	}
	return nil
}

// Item is a record of the memory that matters for a message.
type Item struct {
	// ID is the id of the record.
	ID int64
	// Kind is what it is.
	Kind store.Kind
	// CreatedAt is when it was written.
	CreatedAt time.Time
	// FirstLine names it.
	FirstLine string
	// Takeaway is what it changes for the message, in a sentence the agent reads.
	Takeaway string
}

// Result is where the recall of a turn stands.
type Result struct {
	// State is where it stands.
	State State
	// Items are the picks, in the order the selector gave them; set for StateReady alone.
	Items []Item
}

// Recalls starts and delivers the recalls, in the memory of the server.
type Recalls interface {
	// Start starts the recall of m and returns at once; the recall reads the records created
	// before now, in the scope CURRENT of m.Project, without those of m.Session of the last
	// Recent. Starting the recall of a turn again changes nothing. ErrInvalidRecall as
	// Message.Validate.
	Start(ctx context.Context, person int64, m Message) error
	// Get returns where the recall of key stands, however often it is asked, until it is Keep
	// old: delivering it once is the business of the machine, which may ask again for an answer it
	// never received. StateNotFound for none.
	Get(ctx context.Context, person int64, key Key) (Result, error)
	// Drop takes the record id out of the recalls the person has kept, at work or ready.
	Drop(ctx context.Context, person, id int64) error
}
