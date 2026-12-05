package mcptest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/project"
)

// Day is the date of everything a Fake holds, so that the answers a test reads never change.
var Day = time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)

// Fake is a Memory held in memory, for the tests of what reads or writes the memory: it keeps the
// contract, finds a fact by its words, and places it in the project of the session that learned
// it, or with the user when the session had none. It keeps nothing past its test.
type Fake struct {
	mu       sync.Mutex
	last     mcp.ID
	facts    map[mcp.ID]*held
	projects map[string]bool
}

// held is a fact the Fake holds, and the project it was written in.
type held struct {
	entry   mcp.Entry
	project project.Project
}

var _ mcp.Memory = (*Fake)(nil)

// NewFake returns a Fake that holds nothing.
func NewFake() *Fake {
	return &Fake{facts: map[mcp.ID]*held{}, projects: map[string]bool{}}
}

// ended fails a call whose context ended, as a call of a client would.
func ended(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the call ended: %w", err)
	}
	return nil
}

// Search returns the facts that hold a word of the query, those that hold the most first, then the
// newest, among those of the user and of the projects the query reads.
func (f *Fake) Search(ctx context.Context, query mcp.Query) ([]mcp.Hit, error) {
	if err := ended(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if query.In != "" && query.In != mcp.AllProjects && !f.projects[query.In] {
		return nil, mcp.ErrUnknownProject
	}
	words := strings.Fields(strings.ToLower(query.Text))
	type scored struct {
		hit   mcp.Hit
		score int
	}
	var found []scored
	for _, h := range f.facts {
		if !reads(query, h) {
			continue
		}
		text := strings.ToLower(h.entry.Text)
		score := 0
		for _, word := range words {
			if strings.Contains(text, word) {
				score++
			}
		}
		if score > 0 {
			found = append(found, scored{hit: mcp.Hit{Item: h.entry.Item, Line: h.entry.Text}, score: score})
		}
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.hit.ID, a.hit.ID))
	})
	hits := make([]mcp.Hit, 0, min(len(found), query.Limit))
	for _, s := range found[:min(len(found), query.Limit)] {
		hits = append(hits, s.hit)
	}
	return hits, nil
}

// reads tells whether a query reads a fact: always one of the user, one of a project when the
// query reads that project.
func reads(query mcp.Query, h *held) bool {
	switch {
	case h.entry.Place.Level == mcp.LevelUser, query.In == mcp.AllProjects:
		return true
	case query.In != "":
		return h.project.Name == query.In
	default:
		return h.project.Key == query.Project.Key
	}
}

// Projects returns the names of the projects a fact was written in, in order.
func (f *Fake) Projects(ctx context.Context) ([]string, error) {
	if err := ended(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	names := make([]string, 0, len(f.projects))
	for name := range f.projects {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

// Get returns the facts it holds of ids, in their order.
func (f *Fake) Get(ctx context.Context, ids []mcp.ID) ([]mcp.Entry, error) {
	if err := ended(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var entries []mcp.Entry
	for _, id := range ids {
		if h, ok := f.facts[id]; ok {
			entries = append(entries, h.entry)
		}
	}
	return entries, nil
}

// Remember keeps a fact, unless one that holds says the same in the same project, and marks the
// one it replaces.
func (f *Fake) Remember(ctx context.Context, fact mcp.Fact) (mcp.Remembered, error) {
	if err := ended(ctx); err != nil {
		return mcp.Remembered{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if fact.Replaces != 0 {
		if _, ok := f.facts[fact.Replaces]; !ok {
			return mcp.Remembered{}, mcp.ErrNotFound
		}
	} else if known, ok := f.known(fact); ok {
		return mcp.Remembered{ID: known, Known: true}, nil
	}
	f.last++
	place := mcp.Place{Level: mcp.LevelUser}
	if !fact.Project.IsZero() {
		place = mcp.Place{Level: mcp.LevelProject, Name: fact.Project.Name}
		f.projects[fact.Project.Name] = true
	}
	f.facts[f.last] = &held{
		entry: mcp.Entry{
			Item: mcp.Item{ID: f.last, Kind: "fact", Place: place, Date: Day},
			Text: fact.Statement,
			Why:  fact.Why,
		},
		project: fact.Project,
	}
	if fact.Replaces != 0 {
		f.facts[fact.Replaces].entry.ReplacedBy = f.last
	}
	return mcp.Remembered{ID: f.last, Replaced: fact.Replaces}, nil
}

// known returns the fact that holds and says the same as fact, in its project.
func (f *Fake) known(fact mcp.Fact) (mcp.ID, bool) {
	for id, h := range f.facts {
		if h.entry.ReplacedBy == 0 && h.project == fact.Project && h.entry.Text == fact.Statement {
			return id, true
		}
	}
	return 0, false
}

// Forget deletes a fact.
func (f *Fake) Forget(ctx context.Context, id mcp.ID) error {
	if err := ended(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.facts[id]; !ok {
		return mcp.ErrNotFound
	}
	delete(f.facts, id)
	return nil
}
