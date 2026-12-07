package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (m *memory) Remember(ctx context.Context, person int64, s Statement) (Remembered, error) {
	// The agent waits for its fact: its calls of the model come before those of the background.
	ctx = jobs.WithPriority(ctx, jobs.PriorityRemember)
	statement, why := strings.TrimSpace(s.Statement), strings.TrimSpace(s.Why)
	if statement == "" {
		return Remembered{}, ErrEmptyStatement
	}
	if s.Replaces != 0 {
		// Before the model is asked: a replaces that names no fact, or one replaced already, writes
		// nothing, and costs nothing.
		if err := m.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
			_, err := m.replaceable(ctx, tx, person, s.Replaces)
			return err
		}); err != nil {
			return Remembered{}, fmt.Errorf("remember a fact: %w", err)
		}
	}
	level, nature, err := m.place(ctx, person, statement, why, s.Project)
	if err != nil {
		return Remembered{}, fmt.Errorf("remember a fact: %w", err)
	}
	d := Draft{
		Statement: statement,
		Place:     records.PlaceIn(level, s.Project),
		Project:   s.Project,
		Nature:    nature,
		Origin:    records.OriginSaidByUser,
		Why:       why,
		CreatedAt: m.now().UTC(),
	}
	done, err := m.mergeTurns.take(ctx, person)
	if err != nil {
		return Remembered{}, fmt.Errorf("remember a fact: %w", err)
	}
	defer done()
	if s.Replaces == 0 {
		r, err := m.merge(ctx, person, d)
		if err != nil {
			return Remembered{}, fmt.Errorf("remember a fact: %w", err)
		}
		return r, nil
	}
	var r Remembered
	if err := m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		old, err := m.replaceable(ctx, tx, person, s.Replaces)
		if err != nil {
			return err
		}
		r, err = m.replace(ctx, tx, person, d, old.ID)
		return err
	}); err != nil {
		return Remembered{}, fmt.Errorf("remember a fact: %w", err)
	}
	return r, nil
}

// place asks the strong model for the level and the nature of a statement of person written in p
// (the placing prompt).
func (m *memory) place(ctx context.Context, person int64, statement, why string, p project.Project) (records.Level, records.Nature, error) {
	var answer placingAnswer
	if err := ask(ctx, m.model, person, placing, newPlacingInput(statement, why, p), &answer); err != nil {
		return "", "", err
	}
	level, err := records.ParseLevel(answer.Level)
	if err != nil {
		return "", "", unfollowed(placing)
	}
	nature, err := records.ParseNature(answer.Nature)
	if err != nil {
		return "", "", unfollowed(placing)
	}
	return level, nature, nil
}

// replaceable returns the fact id of the person that an explicit replaces names: ErrFactNotFound
// when they hold none, a *NotAFactError when they hold a record of another kind under id,
// ErrFactReplaced when it is replaced already.
func (m *memory) replaceable(ctx context.Context, tx store.Tx, person, id int64) (Fact, error) {
	f, err := m.fact(ctx, tx, person, id)
	if errors.Is(err, ErrFactNotFound) {
		return Fact{}, m.notAFact(ctx, tx, person, id, err)
	}
	if err != nil {
		return Fact{}, err
	}
	if f.State == records.StateReplaced {
		return Fact{}, fmt.Errorf("the fact %d: %w", id, ErrFactReplaced)
	}
	return f, nil
}

// notAFact is the error of a replaces that names no fact of the person: a *NotAFactError when they
// hold a record of another kind under id, notFound otherwise. The sequence and the keeper are read
// for the person alone, so that an id of another person, never given, or forgotten, is notFound
// alike.
func (m *memory) notAFact(ctx context.Context, tx store.Tx, person, id int64, notFound error) error {
	kind, err := tx.IDs().Kind(ctx, person, id)
	switch {
	case errors.Is(err, store.ErrIDNotFound):
		return notFound
	case err != nil:
		return err
	case kind == store.KindFact:
		// A fact forgotten: its id names nothing any more.
		return notFound
	}
	keeper, err := m.keepers.Of(tx, kind)
	if err != nil {
		return err
	}
	held, err := keeper.Get(ctx, person, []int64{id})
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return notFound
	}
	return &NotAFactError{ID: id, Kind: kind}
}

// fact returns the fact id of the person; ErrFactNotFound when they hold none.
func (m *memory) fact(ctx context.Context, tx store.Tx, person, id int64) (Fact, error) {
	found, err := m.facts(tx).Get(ctx, person, []int64{id})
	if err != nil {
		return Fact{}, err
	}
	if len(found) == 0 {
		return Fact{}, fmt.Errorf("the fact %d: %w", id, ErrFactNotFound)
	}
	return found[0], nil
}
