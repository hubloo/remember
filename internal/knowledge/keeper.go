package knowledge

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// newKeeper returns the records.KindKeeper of the facts, which Fx adds to records.KeepersGroup: the
// facts and their documents, bound to the same unit of work.
func newKeeper(facts store.Repository[Facts], documents store.Repository[search.Documents]) records.KindKeeper {
	return records.KindKeeper{Kind: store.KindFact, Keeper: func(tx store.Tx) records.Keeper {
		return &factKeeper{facts: facts(tx), documents: documents(tx)}
	}}
}

// factKeeper keeps the facts as records, each with its document.
type factKeeper struct {
	facts     Facts
	documents search.Documents
}

func (k *factKeeper) Get(ctx context.Context, person int64, ids []int64) ([]records.Record, error) {
	found, err := k.facts.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	out := make([]records.Record, len(found))
	for i, f := range found {
		out[i] = records.Record{
			ID:         f.ID,
			Kind:       store.KindFact,
			Level:      f.Place.Level,
			Project:    f.Project,
			CreatedAt:  f.CreatedAt,
			Text:       render(f),
			State:      f.State,
			ReplacedBy: f.ReplacedBy,
		}
	}
	return out, nil
}

// Restore writes r as it comes, its state and its date, without merging it.
func (k *factKeeper) Restore(ctx context.Context, person int64, r records.Restored) (int64, error) {
	if r.Kind != store.KindFact {
		return 0, fmt.Errorf("%w: a %s is not a fact", records.ErrInvalidRestore, r.Kind)
	}
	statement := strings.TrimSpace(r.Text)
	id, found, err := k.facts.Find(ctx, person, r.Project.Key, r.CreatedAt, statement)
	if err != nil || found {
		return id, err
	}
	f := Fact{
		Statement:  statement,
		Place:      records.PlaceIn(r.Level, r.Project),
		Project:    r.Project,
		Nature:     r.Nature,
		Origin:     r.Origin,
		Why:        strings.TrimSpace(r.Why),
		State:      r.State,
		ReplacedBy: r.ReplacedBy,
		CreatedAt:  r.CreatedAt.UTC(),
	}
	if f.State == "" {
		f.State = records.StateActive
	}
	if f.ID, err = k.facts.Add(ctx, person, f); err != nil {
		return 0, err
	}
	if err := k.documents.Put(ctx, person, document(f)); err != nil {
		return 0, fmt.Errorf("restore a fact: %w", err)
	}
	return f.ID, nil
}

func (k *factKeeper) Delete(ctx context.Context, person, id int64) (records.Text, error) {
	f, err := k.get(ctx, person, id)
	if err != nil {
		return records.Text{}, err
	}
	if err := k.facts.Delete(ctx, person, id); err != nil {
		return records.Text{}, err
	}
	if err := k.documents.Delete(ctx, person, id); err != nil {
		return records.Text{}, fmt.Errorf("delete a fact: %w", err)
	}
	return text(f), nil
}

func (k *factKeeper) Texts(ctx context.Context, person int64, ids []int64) ([]records.Text, error) {
	found, err := k.facts.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	out := make([]records.Text, len(found))
	for i, f := range found {
		out[i] = text(f)
	}
	return out, nil
}

// Rewrite replaces the statement and the why of the fact by those t holds, and puts its document
// again, which loses its vector.
func (k *factKeeper) Rewrite(ctx context.Context, person int64, t records.Text) error {
	f, err := k.get(ctx, person, t.ID)
	if err != nil {
		return err
	}
	if statement, ok := t.Fields[records.FieldStatement]; ok {
		f.Statement = statement
	}
	if why, ok := t.Fields[records.FieldWhy]; ok {
		f.Why = why
	}
	if err := k.facts.Update(ctx, person, f); err != nil {
		return err
	}
	if err := k.documents.Put(ctx, person, document(f)); err != nil {
		return fmt.Errorf("rewrite a fact: %w", err)
	}
	return nil
}

// OfSessions returns none: a fact belongs to no session.
func (k *factKeeper) OfSessions(context.Context, int64, []records.SessionKey) ([]int64, error) {
	return nil, nil
}

// get returns the fact id; records.ErrNotFound when the person holds none.
func (k *factKeeper) get(ctx context.Context, person, id int64) (Fact, error) {
	found, err := k.facts.Get(ctx, person, []int64{id})
	if err != nil {
		return Fact{}, err
	}
	if len(found) == 0 {
		return Fact{}, fmt.Errorf("the fact %d: %w", id, records.ErrNotFound)
	}
	return found[0], nil
}

// text returns the fields of text of f.
func text(f Fact) records.Text {
	return records.Text{
		ID:     f.ID,
		Kind:   store.KindFact,
		Fields: map[string]string{records.FieldStatement: f.Statement, records.FieldWhy: f.Why},
	}
}

// render returns f as the agent reads it in full: its statement, then its why, its nature and its
// origin, and the entries it came from.
func render(f Fact) string {
	var b strings.Builder
	b.WriteString(f.Statement)
	if f.Why != "" {
		b.WriteString("\nWhy: " + f.Why)
	}
	b.WriteString("\nNature: " + words(string(f.Nature)) + ". Origin: " + words(string(f.Origin)) + ".")
	if len(f.Sources) > 0 {
		sources := make([]string, len(f.Sources))
		for i, s := range f.Sources {
			sources[i] = "#" + strconv.FormatInt(s, 10)
		}
		b.WriteString("\nSources: " + strings.Join(sources, ", "))
	}
	return b.String()
}

// words returns a value of the prompts and the database as words: said-by-user, said by user.
func words(value string) string {
	return strings.ReplaceAll(value, "-", " ")
}

// document returns the document of f in the index: its statement names it, its statement and its
// why are what the search reads. The organization of a fact of the organization level is the one it
// holds in; that of another fact, the organization of the project it was written in.
func document(f Fact) search.Document {
	organization := f.Project.Organization
	if f.Place.Level == records.LevelOrganization {
		organization = f.Place.Key
	}
	body := f.Statement
	if f.Why != "" {
		body += "\n" + f.Why
	}
	return search.Document{
		ID:           f.ID,
		Kind:         store.KindFact,
		Project:      f.Project.Key,
		Organization: organization,
		Level:        f.Place.Level,
		State:        f.State,
		CreatedAt:    f.CreatedAt,
		Text:         body,
		FirstLine:    f.Statement,
		Live:         f.State.Live(),
	}
}
