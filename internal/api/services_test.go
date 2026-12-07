package api_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/hubloo/remember/internal/api/admin"
	"github.com/hubloo/remember/internal/api/apitest"
	credentialsapi "github.com/hubloo/remember/internal/api/credentials"
	"github.com/hubloo/remember/internal/api/memory"
	"github.com/hubloo/remember/internal/api/pairing"
	projectapi "github.com/hubloo/remember/internal/api/project"
	recallapi "github.com/hubloo/remember/internal/api/recall"
	recapapi "github.com/hubloo/remember/internal/api/recap"
	"github.com/hubloo/remember/internal/api/turn"
	"github.com/hubloo/remember/internal/credential"
	credentialmocks "github.com/hubloo/remember/internal/credential/mocks"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/internal/journal"
	journalmocks "github.com/hubloo/remember/internal/journal/mocks"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgemocks "github.com/hubloo/remember/internal/knowledge/mocks"
	"github.com/hubloo/remember/internal/person"
	personmocks "github.com/hubloo/remember/internal/person/mocks"
	recalldomain "github.com/hubloo/remember/internal/recall"
	recallmocks "github.com/hubloo/remember/internal/recall/mocks"
	"github.com/hubloo/remember/internal/recap"
	recapmocks "github.com/hubloo/remember/internal/recap/mocks"
	"github.com/hubloo/remember/internal/records"
	recordsmocks "github.com/hubloo/remember/internal/records/mocks"
	"github.com/hubloo/remember/internal/search"
	searchmocks "github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/session"
	sessionmocks "github.com/hubloo/remember/internal/session/mocks"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// wildcard is a wildcard of the path of a route.
var wildcard = regexp.MustCompile(`\{[^}]*\}`)

// callerOf is the caller of each listener.
var callerOf = map[string]transport.Identity{
	apitest.Socket: apitest.Owner, apitest.Network: apitest.Laptop, apitest.Join: apitest.Joiner,
}

// rule is the method and the path the schema serves an RPC on.
type rule struct {
	rpc          protoreflect.FullName
	method, path string
}

// rules returns the routes of every RPC of the schema.
func rules(t *testing.T) []rule {
	t.Helper()
	var all []rule
	pkg := rememberv1.File_remember_v1_turn_proto.Package()
	protoregistry.GlobalFiles.RangeFilesByPackage(pkg, func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			methods := file.Services().Get(i).Methods()
			for j := range methods.Len() {
				m := methods.Get(j)
				h, ok := proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule)
				require.True(t, ok, m.FullName())
				r := rule{rpc: m.FullName()}
				switch {
				case h.GetGet() != "":
					r.method, r.path = http.MethodGet, h.GetGet()
				case h.GetPost() != "":
					r.method, r.path = http.MethodPost, h.GetPost()
				case h.GetDelete() != "":
					r.method, r.path = http.MethodDelete, h.GetDelete()
				case h.GetPut() != "":
					r.method, r.path = http.MethodPut, h.GetPut()
				}
				all = append(all, r)
			}
		}
		return true
	})
	return all
}

func TestTheModulesOfEveryServiceServeTheWholeSchemaTogether(t *testing.T) {
	s := apitest.New(t,
		turn.Module, recallapi.Module, recapapi.Module, memory.Module, projectapi.Module, pairing.Module,
		admin.Module, credentialsapi.Module,
		fx.Provide(
			func() journal.Journal { return journalmocks.NewJournal(t) },
			func() session.Ender { return sessionmocks.NewEnder(t) },
			func() recalldomain.Recalls { return recallmocks.NewRecalls(t) },
			func() recap.Builder { return recapmocks.NewBuilder(t) },
			func() search.Searcher { return searchmocks.NewSearcher(t) },
			func() search.Index { return searchmocks.NewIndex(t) },
			func() records.Records { return recordsmocks.NewRecords(t) },
			func() knowledge.Knowledge { return knowledgemocks.NewKnowledge(t) },
			func() person.Pairing { return personmocks.NewPairing(t) },
			func() person.Directory { return personmocks.NewDirectory(t) },
			func() embedding.Embedder { return embeddingtest.NewFake("bge-m3", 8) },
			func() credential.Keeper { return credentialmocks.NewKeeper(t) },
		),
	)

	all := rules(t)
	require.Len(t, all, 20)
	for _, r := range all {
		target := wildcard.ReplaceAllString(r.path, "1")
		callers := []string{apitest.Socket, apitest.Network}
		switch {
		case strings.HasPrefix(r.path, "/v1/admin/"):
			callers = []string{apitest.Socket}
		case r.path == "/v1/join":
			callers = []string{apitest.Join}
		}
		for _, listener := range callers {
			id := callerOf[listener]

			// A method no route serves reaches the path without reaching a domain.
			rec := s.DoOn(listener, id, http.MethodPatch, target, nil)

			assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, "%s on the %s", r.rpc, listener)
			assert.Contains(t, rec.Header().Get("Allow"), r.method, "%s on the %s", r.rpc, listener)
		}
	}
}
