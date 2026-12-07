package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// openThreadsLimit is how many open threads of its project, the most recent, the end of a session
// shows the model: those a session may close, within a prompt of a bounded size.
const openThreadsLimit = 50

// EnderParams are what the Ender needs: the repositories of its units of work, bound by the
// implementations of the domains, and the models.
type EnderParams struct {
	fx.In

	Store     store.Store
	Sessions  store.Repository[Sessions]
	Summaries store.Repository[Summaries]
	Threads   store.Repository[Threads]
	Traces    store.Repository[journal.Traces]
	Entries   store.Repository[journal.Entries]
	Drafts    store.Repository[knowledge.Drafts]
	Documents store.Repository[search.Documents]
	Models    model.Registry
	// Waker wakes the work of the ends once an end is asked, and the merge of the facts once an
	// end keeps some as drafts: each runs at once.
	Waker jobs.Waker
}

// ender ends the sessions, at the time now gives.
type ender struct {
	p   EnderParams
	now func() time.Time
}

// NewEnder returns the Ender of the sessions.
func NewEnder(p EnderParams) Ender {
	return newEnder(p, time.Now)
}

func newEnder(p EnderParams, now func() time.Time) *ender {
	return &ender{p: p, now: now}
}

// AskEnd sets the end asked of a session with a turn its last end did not cover, then wakes the
// work of the ends: an end asked again for the turns it covered changes nothing.
func (e *ender) AskEnd(ctx context.Context, person int64, end End) error {
	if err := end.Validate(); err != nil {
		return err
	}
	var asked bool
	err := e.p.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		s, err := e.p.Sessions(tx).Find(ctx, person, end.Session)
		if errors.Is(err, ErrSessionNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if end.TurnCount <= s.TurnsEnded {
			return nil
		}
		asked, err = e.p.Sessions(tx).AskEnd(ctx, person, end.Session, end.TurnCount)
		return err
	})
	if err != nil {
		return fmt.Errorf("ask for the end of a session: %w", err)
	}
	if asked {
		e.p.Waker.Wake(WorkName)
	}
	return nil
}

// End reads what the end covers in a unit of work that only reads, asks the model outside any,
// and writes the end in a unit of work that checks first that the session did not change in
// between: an end written meanwhile, a trace received of a turn the end covers, a record the model
// read forgotten or rewritten. Then it writes nothing, and the session, still due, is ended again
// from what it holds then. An end too long for the model at once covers the turns of the first
// half of its entries, then of a half of those, until the model reads them: the session, still
// due, is ended again for the rest.
func (e *ender) End(ctx context.Context, person, id int64) error {
	r, err := e.read(ctx, person, id)
	if err != nil || !r.due {
		return err
	}
	var out ending
	for len(r.entries) > 0 {
		out, err = e.ask(ctx, person, r)
		if !errors.Is(err, model.ErrPromptTooLong) || len(r.entries) == 1 {
			break
		}
		r = r.firstHalf()
	}
	if err != nil {
		return err
	}
	var written bool
	err = e.p.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		written, err = e.write(ctx, tx, person, r, out)
		return err
	})
	if err != nil {
		return fmt.Errorf("write the end of a session: %w", err)
	}
	if written && len(out.facts) > 0 {
		e.p.Waker.Wake(knowledge.MergeWorkName)
	}
	return nil
}

// reading is what the end of a session read.
type reading struct {
	// due tells whether the end is due, no trace of the session pending; the rest is empty when
	// it is not.
	due     bool
	session Session
	// covers is the turns the end covers, which become the turns ended of the session.
	covers int
	// entries are the entries of the turns the end covers.
	entries []journal.Entry
	// earlier is the latest summary of a session ended before; the zero Summary for none.
	earlier Summary
	// threads are the open threads of the project of the session, the most recent first.
	threads []Thread
}

func (e *ender) read(ctx context.Context, person, id int64) (reading, error) {
	var r reading
	err := e.p.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		s, err := e.p.Sessions(tx).Get(ctx, person, id)
		if err != nil {
			return err
		}
		if !s.EndDue(e.now()) {
			return nil
		}
		pending, err := e.p.Traces(tx).Pending(ctx, person, s.Key)
		if err != nil || pending > 0 {
			return err
		}
		r.due, r.session, r.covers = true, s, s.EndCovers()
		r.entries, err = e.p.Entries(tx).OfTurns(ctx, person, s.Key, s.TurnsEnded, r.covers)
		if err != nil || len(r.entries) == 0 {
			return err
		}
		if s.TurnsEnded > 0 {
			if r.earlier, err = e.latest(ctx, tx, person, s.Key); err != nil {
				return err
			}
		}
		r.threads, err = e.p.Threads(tx).Open(ctx, person, s.Project.Key, time.Time{}, openThreadsLimit)
		return err
	})
	if err != nil {
		return reading{}, fmt.Errorf("read the end of a session: %w", err)
	}
	return r, nil
}

// firstHalf returns r covering the turns of the first half of its entries alone.
func (r reading) firstHalf() reading {
	r.covers = r.entries[len(r.entries)/2-1].Turn
	kept := len(r.entries) / 2
	for kept < len(r.entries) && r.entries[kept].Turn <= r.covers {
		kept++
	}
	r.entries = r.entries[:kept]
	return r
}

// ask asks the strong model for the end r covers, of a session of person (the session end prompt).
func (e *ender) ask(ctx context.Context, person int64, r reading) (ending, error) {
	strong, err := e.p.Models.Model(model.Strong)
	if err != nil {
		return ending{}, fmt.Errorf("find the model of the session end: %w", err)
	}
	req := endRequest(r.session.Project, r.entries, r.earlier.Text, r.threads)
	req.Person = person
	resp, err := strong.Complete(ctx, req)
	if err != nil {
		return ending{}, fmt.Errorf("ask for the end of a session: %w", err)
	}
	return readEnding(resp.Text, r.session.Project, r.entries, r.threads)
}

// latest returns the latest summary of the session key; the zero Summary for none.
func (e *ender) latest(ctx context.Context, tx store.Tx, person int64, key records.SessionKey) (Summary, error) {
	latest, found, err := e.p.Summaries(tx).Latest(ctx, person, key)
	if err != nil || !found {
		return Summary{}, err
	}
	return latest, nil
}

// write writes out, the end r read, in the unit of work tx, unless the session changed since r:
// false when it wrote nothing.
func (e *ender) write(ctx context.Context, tx store.Tx, person int64, r reading, out ending) (bool, error) {
	s, err := e.p.Sessions(tx).Get(ctx, person, r.session.ID)
	if err != nil {
		return false, err
	}
	if s.TurnsEnded != r.session.TurnsEnded {
		return false, nil
	}
	held, err := e.heldBack(ctx, tx, person, r, s)
	if err != nil || held {
		return false, err
	}
	entries, err := e.p.Entries(tx).OfTurns(ctx, person, s.Key, r.session.TurnsEnded, r.covers)
	if err != nil || !sameEntries(entries, r.entries) {
		return false, err
	}
	if len(r.entries) > 0 {
		if r.session.TurnsEnded > 0 {
			earlier, err := e.latest(ctx, tx, person, s.Key)
			if err != nil || earlier.ID != r.earlier.ID || earlier.Text != r.earlier.Text {
				return false, err
			}
		}
		shown, same, err := e.reread(ctx, tx, person, r.threads)
		if err != nil || !same {
			return false, err
		}
		if err := e.writeEnding(ctx, tx, person, s, out, shown); err != nil {
			return false, err
		}
	}
	return true, e.p.Sessions(tx).Ended(ctx, person, s.ID, r.covers)
}

// heldBack tells whether a trace of a turn the end r covers came while the model answered, and
// is pending: the end would cover a turn without its entry. A turn received since r is above the
// turns r read received, so only an end that covers more turns than those can be held back; the
// turns a resumed session receives above those its end covers wait for its next end.
func (e *ender) heldBack(ctx context.Context, tx store.Tx, person int64, r reading, now Session) (bool, error) {
	if now.TurnsReceived == r.session.TurnsReceived || r.session.TurnsReceived >= r.covers {
		return false, nil
	}
	pending, err := e.p.Traces(tx).Pending(ctx, person, now.Key)
	return pending > 0, err
}

// reread reads again the threads the model was shown, by their ids: false when one was forgotten
// or rewritten since, which the answer may repeat. One closed since is the same thread.
func (e *ender) reread(ctx context.Context, tx store.Tx, person int64, shown []Thread) (map[int64]Thread, bool, error) {
	if len(shown) == 0 {
		return nil, true, nil
	}
	ids := make([]int64, len(shown))
	for i, t := range shown {
		ids[i] = t.ID
	}
	threads, err := e.p.Threads(tx).Get(ctx, person, ids)
	if err != nil {
		return nil, false, err
	}
	byID := make(map[int64]Thread, len(threads))
	for _, t := range threads {
		byID[t.ID] = t
	}
	for _, t := range shown {
		now, found := byID[t.ID]
		if !found || now.Subject != t.Subject || now.Text != t.Text {
			return nil, false, nil
		}
	}
	return byID, true, nil
}

// writeEnding writes the summary of s, closes the threads it closed among shown, writes the threads
// it left and adds the facts it found as drafts, each record with its document.
func (e *ender) writeEnding(
	ctx context.Context, tx store.Tx, person int64, s Session, out ending, shown map[int64]Thread,
) error {
	now := e.now()
	documents := e.p.Documents(tx)
	summary := Summary{Session: s.Key, Machine: s.Machine, Project: s.Project, Text: out.summary, CreatedAt: now}
	id, err := e.p.Summaries(tx).Add(ctx, person, summary)
	if err != nil {
		return err
	}
	summary.ID = id
	if err := documents.Put(ctx, person, summaryDocument(summary)); err != nil {
		return fmt.Errorf("index the summary of a session: %w", err)
	}
	if err := e.close(ctx, tx, person, s, out.closed, shown); err != nil {
		return err
	}
	for _, left := range out.left {
		t := Thread{
			Session: s.Key, Machine: s.Machine, Project: s.Project, Subject: left.Subject, Text: left.Text,
			CreatedAt: now,
		}
		if t.ID, err = e.p.Threads(tx).Add(ctx, person, t); err != nil {
			return err
		}
		if err := documents.Put(ctx, person, threadDocument(t)); err != nil {
			return fmt.Errorf("index a thread left: %w", err)
		}
	}
	for _, draft := range out.facts {
		draft.CreatedAt = now
		if _, err := e.p.Drafts(tx).Add(ctx, person, draft); err != nil {
			return fmt.Errorf("keep a fact found at the end of a session: %w", err)
		}
	}
	return nil
}

// close closes those of ids still open among shown, the threads the model was shown as they are
// now, closed by s, and takes their documents out of the search: one may have been closed since
// the model read it.
func (e *ender) close(
	ctx context.Context, tx store.Tx, person int64, s Session, ids []int64, shown map[int64]Thread,
) error {
	var open []int64
	for _, id := range ids {
		if t, found := shown[id]; found && !t.Closed {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return nil
	}
	if err := e.p.Threads(tx).Close(ctx, person, open, s.Key); err != nil {
		return err
	}
	for _, id := range open {
		if err := e.p.Documents(tx).SetLive(ctx, person, id, false, ""); err != nil {
			return fmt.Errorf("take a closed thread out of the search: %w", err)
		}
	}
	return nil
}

// sameEntries tells whether a and b hold the same entries in the same order, by their ids and
// what a rewrite changes: their line and their why.
func sameEntries(a, b []journal.Entry) bool {
	return slices.EqualFunc(a, b, func(x, y journal.Entry) bool {
		return x.ID == y.ID && x.Line == y.Line && x.Why == y.Why
	})
}
