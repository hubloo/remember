package recap

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
)

// day is how a thread gives its day: no year, since a thread in the recap is ThreadsDays old at
// most.
const day = "2 Jan"

// natureRanks is the place of each nature in the order a section of facts gives them.
var natureRanks = func() map[records.Nature]int {
	ranks := make(map[records.Nature]int, len(records.Natures()))
	for rank, nature := range records.Natures() {
		ranks[nature] = rank
	}
	return ranks
}()

type builder struct {
	store    store.Store
	facts    store.Repository[knowledge.Facts]
	threads  store.Repository[session.Threads]
	machines Machines
	now      func() time.Time
}

// NewBuilder returns the Builder that reads the facts and the open threads through their
// repositories, in one unit of work that only reads, and the names of the machines through
// machines. A thread gives its day in the time zone of the server.
func NewBuilder(s store.Store, facts store.Repository[knowledge.Facts], threads store.Repository[session.Threads], machines Machines) Builder {
	return newBuilder(s, facts, threads, machines, time.Now)
}

func newBuilder(s store.Store, facts store.Repository[knowledge.Facts], threads store.Repository[session.Threads], machines Machines, now func() time.Time) *builder {
	return &builder{store: s, facts: facts, threads: threads, machines: machines, now: now}
}

// memory is what a recap is built from: the live facts of each section, and the open threads.
type memory struct {
	user, organization, project []knowledge.Fact
	threads                     []session.Thread
}

// Build reads the time once, so that a recap is built at one instant: the threads it keeps and the
// time zone of their days.
func (b *builder) Build(ctx context.Context, person int64, p project.Project) (string, error) {
	now := b.now()
	m, err := b.read(ctx, person, p, now.AddDate(0, 0, -ThreadsDays))
	if err != nil {
		return "", err
	}
	names, err := b.names(ctx, person, m.threads)
	if err != nil {
		return "", err
	}
	return newSections(
		factLines(m.user),
		factLines(m.organization),
		factLines(m.project),
		threadLines(m.threads, names, now.Location()),
	).write(), nil
}

// read reads the memory of p in one unit of work that only reads, so that the recap sees one state
// of it: the facts of the user, of the organization of p when it has one, and of p when it is a
// project; the threads of p left open since since.
func (b *builder) read(ctx context.Context, person int64, p project.Project, since time.Time) (memory, error) {
	var m memory
	err := b.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		facts := b.facts(tx)
		var err error
		if m.user, err = active(ctx, facts, person, records.Place{Level: records.LevelUser}); err != nil {
			return err
		}
		if p.Organization != "" {
			place := records.Place{Level: records.LevelOrganization, Key: p.Organization}
			if m.organization, err = active(ctx, facts, person, place); err != nil {
				return err
			}
		}
		if !p.IsZero() {
			place := records.Place{Level: records.LevelProject, Key: p.Key}
			if m.project, err = active(ctx, facts, person, place); err != nil {
				return err
			}
		}
		threads, err := b.threads(tx).Open(ctx, person, p.Key, since, 0)
		if err != nil {
			return fmt.Errorf("read the open threads: %w", err)
		}
		m.threads = ordered(threads, func(t session.Thread) bool {
			return t.Closed || t.CreatedAt.Before(since)
		}, recentThreadFirst)
		return nil
	})
	return m, err
}

// names reads the names of the machines of the person, outside the unit of work, which their
// repository does not join; only for threads a machine left, since the others give their day alone.
func (b *builder) names(ctx context.Context, person int64, threads []session.Thread) (map[int64]string, error) {
	if !slices.ContainsFunc(threads, func(t session.Thread) bool { return t.Machine != 0 }) {
		return nil, nil
	}
	names, err := b.machines.Names(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("read the names of the machines: %w", err)
	}
	return names, nil
}

// active reads the active facts of place, in the order of their section.
func active(ctx context.Context, facts knowledge.Facts, person int64, place records.Place) ([]knowledge.Fact, error) {
	got, err := facts.Active(ctx, person, place)
	if err != nil {
		return nil, fmt.Errorf("read the facts of the %s level: %w", place.Level, err)
	}
	return ordered(got, func(f knowledge.Fact) bool { return !f.State.Live() }, byNatureThenRecent), nil
}

// ordered drops from xs, in place, what drop names, and sorts the rest by compare. The
// repositories give them dropped and sorted already, which costs a pass and writes nothing; doing
// it again keeps out of the recap a record that is not live whatever a repository gives, and makes
// it the same for the same memory whatever order a repository leaves between ties.
func ordered[T any](xs []T, drop func(T) bool, compare func(a, b T) int) []T {
	xs = slices.DeleteFunc(xs, drop)
	if !slices.IsSortedFunc(xs, compare) {
		slices.SortFunc(xs, compare)
	}
	return xs
}

// byNatureThenRecent orders the facts of a section: by nature, in the order of records.Natures, a
// nature it does not know last; within a nature, the most recent first.
func byNatureThenRecent(a, b knowledge.Fact) int {
	if c := cmp.Compare(natureRank(a.Nature), natureRank(b.Nature)); c != 0 {
		return c
	}
	return recentFirst(a.CreatedAt, a.ID, b.CreatedAt, b.ID)
}

func natureRank(n records.Nature) int {
	if rank, ok := natureRanks[n]; ok {
		return rank
	}
	return len(natureRanks)
}

// recentThreadFirst orders the open threads: the most recent first.
func recentThreadFirst(a, b session.Thread) int {
	return recentFirst(a.CreatedAt, a.ID, b.CreatedAt, b.ID)
}

// recentFirst orders two records the most recent first, the larger id first between two of the
// same time, as the sequence gave it later.
func recentFirst(aAt time.Time, aID int64, bAt time.Time, bID int64) int {
	if c := bAt.Compare(aAt); c != 0 {
		return c
	}
	return cmp.Compare(bID, aID)
}

// factLines are the lines of facts: the statement, then the id.
func factLines(facts []knowledge.Fact) lines {
	return lines{count: len(facts), line: func(i int) line {
		return line{text: oneLine(facts[i].Statement), end: idEnd(facts[i].ID)}
	}}
}

// threadLines are the lines of threads: what each is about and what is left, then the name of
// the machine that left it, its day in zone and its id. A thread restored, or whose machine was
// removed, gives its day alone.
func threadLines(threads []session.Thread, names map[int64]string, zone *time.Location) lines {
	return lines{count: len(threads), line: func(i int) line {
		t := threads[i]
		when := t.CreatedAt.In(zone).Format(day)
		if name := oneLine(names[t.Machine]); name != "" {
			when = name + ", " + when
		}
		return line{text: threadText(t), end: " (" + when + ")" + idEnd(t.ID)}
	}}
}

// threadText is the subject of t, then its text. A restored thread takes the first sentence of its
// text as its subject: its text alone says it once.
func threadText(t session.Thread) string {
	subject, text := oneLine(t.Subject), oneLine(t.Text)
	switch {
	case text == "":
		return subject
	case strings.HasPrefix(text, subject):
		return text
	default:
		return subject + ": " + text
	}
}
