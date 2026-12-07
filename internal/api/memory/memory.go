// Package memory serves MemoryService (proto/remember/v1/memory.proto): the tools of the agent over
// the memory of its person, search and get, which read it, remember and forget, which write it.
package memory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// SearchResults is how many records a search answers at most, the best first: the lines the search
// tool of the agent shows (internal/mcp), enough to choose the few it reads in full with get.
const SearchResults = 10

// scopes are the scopes of the schema; any other, UNSPECIFIED or one of a newer schema, is CURRENT
// (docs/conventions/api-evolution.md).
var scopes = map[rememberv1.SearchScope]search.Scope{
	rememberv1.SearchScope_SEARCH_SCOPE_CURRENT: search.ScopeCurrent,
	rememberv1.SearchScope_SEARCH_SCOPE_ALL:     search.ScopeAll,
	rememberv1.SearchScope_SEARCH_SCOPE_NAMED:   search.ScopeNamed,
}

// outcomes are what became of a statement to remember, as the schema carries them.
var outcomes = map[knowledge.Outcome]rememberv1.RememberOutcome{
	knowledge.OutcomeNew:      rememberv1.RememberOutcome_REMEMBER_OUTCOME_NEW,
	knowledge.OutcomeKnown:    rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN,
	knowledge.OutcomeReplaced: rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED,
}

// memory serves MemoryService.
type memory struct {
	searcher  search.Searcher
	records   records.Records
	knowledge knowledge.Knowledge
}

// routes returns the routes of MemoryService.
func routes(s search.Searcher, r records.Records, k knowledge.Knowledge) []api.Route {
	m := &memory{searcher: s, records: r, knowledge: k}
	return []api.Route{
		api.Handle(http.MethodPost, "/v1/search", m.search),
		api.Handle(http.MethodPost, "/v1/get", m.get),
		api.Handle(http.MethodPost, "/v1/remember", m.remember),
		api.Handle(http.MethodPost, "/v1/forget", m.forget),
	}
}

// search answers the best SearchResults live records of the scope that match the query, or, when
// the project NAMED looks in is none of the person's or several, that it is unknown, with the
// projects of the person.
func (m *memory) search(ctx context.Context, id transport.Identity, req *rememberv1.SearchRequest) (*rememberv1.SearchResponse, error) {
	scope, ok := scopes[req.GetScope()]
	if !ok {
		scope = search.ScopeCurrent
	}
	q := search.Query{
		Scope: scope, Project: convert.Project(req.GetProject()), Named: req.GetProjectName(), Limit: SearchResults,
	}
	if strings.TrimSpace(req.GetQuery()) != "" {
		q.Texts = []string{req.GetQuery()}
	}
	found, err := m.searcher.Search(ctx, id.Machine.PersonID, q)
	if err != nil {
		return nil, err
	}
	answer := &rememberv1.SearchResponse{UnknownProject: found.Unknown}
	for _, hit := range found.Hits {
		answer.Results = append(answer.Results, &rememberv1.SearchResult{
			Id:        convert.WireID(hit.ID),
			Kind:      convert.Kinds.Wire(hit.Kind),
			Level:     levelOf(hit.Document),
			Project:   convert.ProjectRef(project.Project{Key: hit.Project, Organization: hit.Organization}),
			CreatedAt: convert.Timestamp(hit.CreatedAt),
			Line:      hit.FirstLine,
		})
	}
	for _, p := range found.KnownProjects {
		answer.KnownProjects = append(answer.KnownProjects, convert.ProjectRef(p))
	}
	return answer, nil
}

// levelOf returns the level of the record of d: that of a fact; for the other kinds, the project
// level, or the user level for a record written outside any project.
func levelOf(d search.Document) rememberv1.Level {
	switch {
	case d.Level != "":
		return convert.Levels.Wire(d.Level)
	case d.Project != "":
		return rememberv1.Level_LEVEL_PROJECT
	default:
		return rememberv1.Level_LEVEL_USER
	}
}

// get answers the records of the ids in full, and the ids the memory of the person does not hold,
// each once, in the order of the ids.
func (m *memory) get(ctx context.Context, id transport.Identity, req *rememberv1.GetRequest) (*rememberv1.GetResponse, error) {
	if n := len(req.GetIds()); n > records.GetLimit {
		return nil, fmt.Errorf("%w: a get reads %d ids at most, not %d", api.ErrPayloadTooLarge, records.GetLimit, n)
	}
	ids := make([]int64, 0, len(req.GetIds()))
	for _, wire := range req.GetIds() {
		if v, ok := convert.ID(wire); ok {
			ids = append(ids, v)
		}
	}
	found, err := m.records.Get(ctx, id.Machine.PersonID, ids)
	if err != nil {
		return nil, err
	}
	answer := &rememberv1.GetResponse{}
	for _, r := range found.Records {
		answer.Records = append(answer.Records, &rememberv1.Record{
			Id:         convert.WireID(r.ID),
			Kind:       convert.Kinds.Wire(r.Kind),
			Level:      convert.Levels.Wire(r.Level),
			Project:    convert.ProjectRef(r.Project),
			CreatedAt:  convert.Timestamp(r.CreatedAt),
			Text:       r.Text,
			State:      convert.States.Wire(r.State),
			ReplacedBy: convert.WireID(r.ReplacedBy),
		})
	}
	missing := make(map[int64]bool, len(found.NotFound))
	for _, v := range found.NotFound {
		missing[v] = true
	}
	seen := make(map[uint64]bool, len(req.GetIds()))
	for _, wire := range req.GetIds() {
		if v, ok := convert.ID(wire); (!ok || missing[v]) && !seen[wire] {
			seen[wire] = true
			answer.NotFound = append(answer.NotFound, wire)
		}
	}
	return answer, nil
}

// remember keeps a fact the person asked to keep, said by the user. A replaces that names a record
// of the person of another kind than a fact is not found, as one that names nothing, but its answer
// names that kind.
func (m *memory) remember(ctx context.Context, id transport.Identity, req *rememberv1.RememberRequest) (*rememberv1.RememberResponse, error) {
	replaces, ok := convert.ID(req.GetReplaces())
	if !ok {
		return nil, fmt.Errorf("%w: the fact it replaces is not one of the person", knowledge.ErrFactNotFound)
	}
	done, err := m.knowledge.Remember(ctx, id.Machine.PersonID, knowledge.Statement{
		Project: convert.Project(req.GetProject()), Statement: req.GetStatement(), Why: req.GetWhy(), Replaces: replaces,
	})
	if notAFact, ok := errors.AsType[*knowledge.NotAFactError](err); ok {
		return nil, &api.KindError{Kind: convert.Kinds.Wire(notAFact.Kind), Err: err}
	}
	if err != nil {
		return nil, err
	}
	outcome, ok := outcomes[done.Outcome]
	if !ok {
		return nil, fmt.Errorf("a fact remembered with the outcome %q, which the schema does not carry", done.Outcome)
	}
	return &rememberv1.RememberResponse{
		Outcome:    outcome,
		Id:         convert.WireID(done.ID),
		ReplacedId: convert.WireID(done.Replaced),
	}, nil
}

// forget deletes a record for real, and answers the records rewritten without it.
func (m *memory) forget(ctx context.Context, id transport.Identity, req *rememberv1.ForgetRequest) (*rememberv1.ForgetResponse, error) {
	target, ok := convert.ID(req.GetId())
	if !ok {
		return nil, fmt.Errorf("%w: the id is over those the server gives", records.ErrNotFound)
	}
	done, err := m.knowledge.Forget(ctx, id.Machine.PersonID, target)
	if err != nil {
		return nil, err
	}
	return &rememberv1.ForgetResponse{Forgotten: convert.WireID(done.ID), Rewritten: convert.WireIDs(done.Rewritten)}, nil
}
