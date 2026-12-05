package client

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The bounds of the calls of the tools, which set none of their own while the agent waits on them.
// A read is quick; remembering asks the strong model of the server to place the fact, then to
// compare it with what the memory knows.
const (
	readBound     = 15 * time.Second
	rememberBound = 2 * time.Minute
	forgetBound   = 30 * time.Second
)

// maxGet is the most ids one get of the API reads.
const maxGet = 50

// noProject is a project name no project bears, folder or repository: a search in it finds
// nothing, and answers the projects of the person instead.
const noProject = "/"

// memory is the Memory of the tools over the client of the server.
type memory struct {
	client Client

	// mu guards known, the projects the last search in a project name the person has none of, or
	// several of, answered: what Projects returns next, rather than ask again.
	mu    sync.Mutex
	known []*rememberv1.ProjectRef
}

// NewMemory returns the Memory of the person c acts for, which the tools of a session read and
// write: each method calls one route of the server, within a bound of its own.
func NewMemory(c Client) mcp.Memory {
	return &memory{client: c}
}

func (m *memory) Search(ctx context.Context, query mcp.Query) ([]mcp.Hit, error) {
	ctx, cancel := context.WithTimeout(ctx, readBound)
	defer cancel()
	req := &rememberv1.SearchRequest{Project: refOf(query.Project), Query: query.Text, Scope: rememberv1.SearchScope_SEARCH_SCOPE_CURRENT}
	switch query.In {
	case "":
	case mcp.AllProjects:
		req.Scope = rememberv1.SearchScope_SEARCH_SCOPE_ALL
	default:
		req.Scope, req.ProjectName = rememberv1.SearchScope_SEARCH_SCOPE_NAMED, query.In
	}
	found, err := m.client.Search(ctx, req)
	if err != nil {
		return nil, memoryError(err, false)
	}
	// The server answers the projects of the person in place of the records when the name names
	// none of them, or several.
	if req.GetScope() == rememberv1.SearchScope_SEARCH_SCOPE_NAMED && len(found.GetKnownProjects()) > 0 {
		m.keep(found.GetKnownProjects())
		return nil, fmt.Errorf("%w: the project names none of the person, or several", mcp.ErrUnknownProject)
	}
	results := found.GetResults()
	if query.Limit > 0 && len(results) > query.Limit {
		results = results[:query.Limit]
	}
	hits := make([]mcp.Hit, 0, len(results))
	for _, r := range results {
		hits = append(hits, mcp.Hit{
			Item: item(r.GetId(), r.GetKind(), r.GetLevel(), r.GetProject(), r.GetCreatedAt()),
			Line: r.GetLine(),
		})
	}
	return hits, nil
}

// Projects returns the projects the last search in an unknown project answered, or asks the server
// for them with a search in a name no project bears.
func (m *memory) Projects(ctx context.Context) ([]string, error) {
	known, ok := m.take()
	if !ok {
		ctx, cancel := context.WithTimeout(ctx, readBound)
		defer cancel()
		found, err := m.client.Search(ctx, &rememberv1.SearchRequest{
			Query: "projects", Scope: rememberv1.SearchScope_SEARCH_SCOPE_NAMED, ProjectName: noProject,
		})
		if err != nil {
			return nil, memoryError(err, false)
		}
		known = found.GetKnownProjects()
	}
	return names(known), nil
}

// keep keeps the projects a search answered for the next call of Projects.
func (m *memory) keep(known []*rememberv1.ProjectRef) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.known = known
}

// take returns the projects a search answered last, once.
func (m *memory) take() ([]*rememberv1.ProjectRef, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	known := m.known
	m.known = nil
	return known, known != nil
}

// names returns the name of each project, in order, or its key when another project of the
// person has the same name, so that each one names a single project for a search.
func names(known []*rememberv1.ProjectRef) []string {
	count := map[string]int{}
	for _, p := range known {
		count[p.GetName()]++
	}
	out := make([]string, 0, len(known))
	for _, p := range known {
		name := p.GetName()
		if name == "" || count[name] > 1 {
			name = p.GetKey()
		}
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func (m *memory) Get(ctx context.Context, ids []mcp.ID) ([]mcp.Entry, error) {
	ctx, cancel := context.WithTimeout(ctx, readBound)
	defer cancel()
	asked := make([]uint64, 0, len(ids))
	for _, id := range ids {
		// An id no record bears names nothing, which the answer leaves out.
		if id > 0 && !slices.Contains(asked, uint64(id)) {
			asked = append(asked, uint64(id))
		}
	}
	var entries []mcp.Entry
	for batch := range slices.Chunk(asked, maxGet) {
		found, err := m.client.Get(ctx, &rememberv1.GetRequest{Ids: batch})
		if err != nil {
			return nil, memoryError(err, false)
		}
		for _, r := range found.GetRecords() {
			entries = append(entries, mcp.Entry{
				Item:       item(r.GetId(), r.GetKind(), r.GetLevel(), r.GetProject(), r.GetCreatedAt()),
				Text:       r.GetText(),
				ReplacedBy: idOf(r.GetReplacedBy()),
			})
		}
	}
	return entries, nil
}

func (m *memory) Remember(ctx context.Context, fact mcp.Fact) (mcp.Remembered, error) {
	ctx, cancel := context.WithTimeout(ctx, rememberBound)
	defer cancel()
	if fact.Replaces < 0 {
		return mcp.Remembered{}, fmt.Errorf("%w: a fact replaces no id below zero", mcp.ErrNotFound)
	}
	done, err := m.client.Remember(ctx, &rememberv1.RememberRequest{
		Project:   refOf(fact.Project),
		Statement: fact.Statement,
		Why:       fact.Why,
		Replaces:  uint64(fact.Replaces),
	})
	if err != nil {
		return mcp.Remembered{}, memoryError(err, true)
	}
	remembered := mcp.Remembered{ID: idOf(done.GetId()), Replaced: idOf(done.GetReplacedId())}
	remembered.Known = done.GetOutcome() == rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN
	return remembered, nil
}

func (m *memory) Forget(ctx context.Context, id mcp.ID) error {
	ctx, cancel := context.WithTimeout(ctx, forgetBound)
	defer cancel()
	if id <= 0 {
		return fmt.Errorf("%w: no record bears an id below one", mcp.ErrNotFound)
	}
	if _, err := m.client.Forget(ctx, &rememberv1.ForgetRequest{Id: uint64(id)}); err != nil {
		return memoryError(err, true)
	}
	return nil
}

// idOf is an id of the server as the tools name it: no sequence of the server reaches the ids past
// the largest the tools take.
func idOf(id uint64) mcp.ID {
	return mcp.ID(min(id, math.MaxInt64))
}

// refOf is the reference of a project in the API, nil for no project.
func refOf(p project.Project) *rememberv1.ProjectRef {
	if p.IsZero() {
		return nil
	}
	return &rememberv1.ProjectRef{Key: p.Key, Organization: p.Organization, Name: p.Name}
}

// item is the head of a record as the tools read it, its date in the local time of the machine.
func item(id uint64, kind rememberv1.Kind, level rememberv1.Level, p *rememberv1.ProjectRef, created *timestamppb.Timestamp) mcp.Item {
	i := mcp.Item{ID: idOf(id), Kind: kindName(kind), Place: place(level, p)}
	if created != nil {
		i.Date = created.AsTime().Local()
	}
	return i
}

// kindName is a kind as the agent reads it; empty for a kind from a newer server, which the tools
// leave out.
func kindName(kind rememberv1.Kind) string {
	switch kind {
	case rememberv1.Kind_KIND_JOURNAL_ENTRY:
		return "entry"
	case rememberv1.Kind_KIND_SESSION_SUMMARY:
		return "summary"
	case rememberv1.Kind_KIND_THREAD:
		return "thread"
	case rememberv1.Kind_KIND_FACT:
		return "fact"
	case rememberv1.Kind_KIND_UNSPECIFIED:
	}
	return ""
}

// place is where a record of level holds, written in p: the user, the organization of p, or p, by
// its name. A level the client does not know is the one of where the record was written.
func place(level rememberv1.Level, p *rememberv1.ProjectRef) mcp.Place {
	switch level {
	case rememberv1.Level_LEVEL_USER:
		return mcp.Place{Level: mcp.LevelUser}
	case rememberv1.Level_LEVEL_ORGANIZATION:
		return mcp.Place{Level: mcp.LevelOrganization, Name: p.GetOrganization()}
	case rememberv1.Level_LEVEL_PROJECT:
	case rememberv1.Level_LEVEL_UNSPECIFIED:
		if p.GetKey() == "" {
			return mcp.Place{Level: mcp.LevelUser}
		}
	}
	return mcp.Place{Level: mcp.LevelProject, Name: cmp.Or(p.GetName(), p.GetKey())}
}

// memoryError is err as the tools read it: mcp.ErrUnreachable when nothing reached the server,
// and, for a write that names a record, mcp.ErrNotFound when the server holds none.
func memoryError(err error, names bool) error {
	switch {
	case errors.Is(err, ErrUnreachable):
		return &translated{as: mcp.ErrUnreachable, err: err}
	case names && errors.Is(err, ErrNotFound):
		return &translated{as: mcp.ErrNotFound, err: err}
	}
	return err
}

// translated is an error of the client that is also an error of the tools.
type translated struct {
	as  error
	err error
}

func (t *translated) Error() string   { return t.err.Error() }
func (t *translated) Unwrap() []error { return []error{t.as, t.err} }
