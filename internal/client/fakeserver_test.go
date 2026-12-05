package client_test

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// day is the date of every record of a memoryServer.
var day = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

// memoryServer is the memory of one person behind the routes of the tools, held in memory: it
// keeps facts, places each in the project it was written in, or with the person outside any, and
// finds them by their words.
type memoryServer struct {
	mu    sync.Mutex
	last  uint64
	facts map[uint64]*rememberv1.Record
}

func newMemoryServer() *memoryServer {
	return &memoryServer{facts: map[uint64]*rememberv1.Record{}}
}

func (s *memoryServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", version)
	mux.HandleFunc("POST /v1/search", s.search)
	mux.HandleFunc("POST /v1/get", s.get)
	mux.HandleFunc("POST /v1/remember", s.remember)
	mux.HandleFunc("POST /v1/forget", s.forget)
	mux.HandleFunc("GET /v1/projects", s.listProjects)
	return mux
}

// read reads the request of r into m, or answers INVALID_ARGUMENT.
func read(w http.ResponseWriter, r *http.Request, m proto.Message) bool {
	if err := readMessage(r, m); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the request is not valid")
		return false
	}
	return true
}

func (s *memoryServer) remember(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.RememberRequest{}
	if !read(w, r, req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.GetReplaces() != 0 {
		if _, ok := s.facts[req.GetReplaces()]; !ok {
			writeError(w, r, http.StatusNotFound, "NOT_FOUND", "the fact to replace is not found")
			return
		}
	} else {
		for id, f := range s.facts {
			if f.GetState() == rememberv1.FactState_FACT_STATE_ACTIVE && f.GetText() == req.GetStatement() &&
				f.GetProject().GetKey() == req.GetProject().GetKey() {
				writeMessage(w, r, http.StatusOK, &rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_KNOWN, Id: id})
				return
			}
		}
	}
	s.last++
	level := rememberv1.Level_LEVEL_USER
	if req.GetProject().GetKey() != "" {
		level = rememberv1.Level_LEVEL_PROJECT
	}
	s.facts[s.last] = &rememberv1.Record{
		Id: s.last, Kind: rememberv1.Kind_KIND_FACT, Level: level, Project: req.GetProject(),
		CreatedAt: timestamppb.New(day), Text: req.GetStatement(), State: rememberv1.FactState_FACT_STATE_ACTIVE,
	}
	answer := &rememberv1.RememberResponse{Outcome: rememberv1.RememberOutcome_REMEMBER_OUTCOME_NEW, Id: s.last}
	if old := req.GetReplaces(); old != 0 {
		s.facts[old].State, s.facts[old].ReplacedBy = rememberv1.FactState_FACT_STATE_REPLACED, s.last
		answer.Outcome, answer.ReplacedId = rememberv1.RememberOutcome_REMEMBER_OUTCOME_REPLACED, old
	}
	writeMessage(w, r, http.StatusOK, answer)
}

func (s *memoryServer) forget(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.ForgetRequest{}
	if !read(w, r, req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.facts[req.GetId()]; !ok {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "the record is not found")
		return
	}
	delete(s.facts, req.GetId())
	writeMessage(w, r, http.StatusOK, &rememberv1.ForgetResponse{Forgotten: req.GetId()})
}

func (s *memoryServer) get(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.GetRequest{}
	if !read(w, r, req) {
		return
	}
	if len(req.GetIds()) > 50 {
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "50 ids at most")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := &rememberv1.GetResponse{}
	for _, id := range req.GetIds() {
		if f, ok := s.facts[id]; ok {
			answer.Records = append(answer.Records, f)
		} else {
			answer.NotFound = append(answer.NotFound, id)
		}
	}
	writeMessage(w, r, http.StatusOK, answer)
}

// search finds the live facts of the scope that hold a word of the query, those that hold the most
// first, then the newest; in a project name that names none of the projects of the person, or
// several, it tells so, with those projects instead.
func (s *memoryServer) search(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.SearchRequest{}
	if !read(w, r, req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reads := func(f *rememberv1.Record) bool {
		return f.GetLevel() == rememberv1.Level_LEVEL_USER || f.GetProject().GetKey() == req.GetProject().GetKey()
	}
	switch req.GetScope() {
	case rememberv1.SearchScope_SEARCH_SCOPE_ALL:
		reads = func(*rememberv1.Record) bool { return true }
	case rememberv1.SearchScope_SEARCH_SCOPE_NAMED:
		known := s.projects()
		named := slices.DeleteFunc(slices.Clone(known), func(p *rememberv1.ProjectRef) bool {
			return p.GetName() != req.GetProjectName() && p.GetKey() != req.GetProjectName()
		})
		if len(named) != 1 {
			writeMessage(w, r, http.StatusOK, &rememberv1.SearchResponse{UnknownProject: true, KnownProjects: known})
			return
		}
		reads = func(f *rememberv1.Record) bool {
			return f.GetLevel() == rememberv1.Level_LEVEL_USER || f.GetProject().GetKey() == named[0].GetKey()
		}
	case rememberv1.SearchScope_SEARCH_SCOPE_UNSPECIFIED, rememberv1.SearchScope_SEARCH_SCOPE_CURRENT:
	}
	type scored struct {
		fact  *rememberv1.Record
		score int
	}
	var found []scored
	words := strings.Fields(strings.ToLower(req.GetQuery()))
	for _, f := range s.facts {
		if f.GetState() != rememberv1.FactState_FACT_STATE_ACTIVE || !reads(f) {
			continue
		}
		score := 0
		for _, word := range words {
			if strings.Contains(strings.ToLower(f.GetText()), word) {
				score++
			}
		}
		if score > 0 {
			found = append(found, scored{fact: f, score: score})
		}
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.fact.GetId(), a.fact.GetId()))
	})
	answer := &rememberv1.SearchResponse{}
	for _, f := range found {
		answer.Results = append(answer.Results, &rememberv1.SearchResult{
			Id: f.fact.GetId(), Kind: f.fact.GetKind(), Level: f.fact.GetLevel(), Project: f.fact.GetProject(),
			CreatedAt: f.fact.GetCreatedAt(), Line: f.fact.GetText(),
		})
	}
	writeMessage(w, r, http.StatusOK, answer)
}

// listProjects answers the projects the facts were written in.
func (s *memoryServer) listProjects(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeMessage(w, r, http.StatusOK, &rememberv1.ListProjectsResponse{Projects: s.projects()})
}

// projects returns the projects the facts were written in, by key.
func (s *memoryServer) projects() []*rememberv1.ProjectRef {
	byKey := map[string]*rememberv1.ProjectRef{}
	for _, f := range s.facts {
		if key := f.GetProject().GetKey(); key != "" {
			byKey[key] = f.GetProject()
		}
	}
	keys := slices.Sorted(maps.Keys(byKey))
	known := make([]*rememberv1.ProjectRef, 0, len(keys))
	for _, key := range keys {
		known = append(known, byKey[key])
	}
	return known
}
