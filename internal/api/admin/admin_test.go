package admin_test

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/admin"
	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/internal/person"
	personmocks "github.com/hubloo/remember/internal/person/mocks"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	recordsmocks "github.com/hubloo/remember/internal/records/mocks"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// written is when the records of the tests were first written.
var written = time.Date(2025, 6, 1, 8, 0, 0, 0, time.UTC)

// fixture is the API serving AdminService on the mocks of the people and of the records, and an
// embedder that gets ready once the test says so.
type fixture struct {
	*apitest.Server
	pairing   *personmocks.Pairing
	directory *personmocks.Directory
	records   *recordsmocks.Records
	embedder  *embeddingtest.Fake
}

func newFixture(t *testing.T, options ...fx.Option) *fixture {
	t.Helper()
	f := &fixture{
		pairing: personmocks.NewPairing(t), directory: personmocks.NewDirectory(t), records: recordsmocks.NewRecords(t),
		embedder: embeddingtest.NewPending("bge-m3", 8),
	}
	f.Server = apitest.New(t, append([]fx.Option{
		admin.Module,
		fx.Provide(func() person.Pairing { return f.pairing }),
		fx.Provide(func() person.Directory { return f.directory }),
		fx.Provide(func() records.Records { return f.records }),
		fx.Provide(func() embedding.Embedder { return f.embedder }),
	}, options...)...)
	return f
}

func TestCreatePairingReturnsTheCodeToTheAdministration(t *testing.T) {
	f := newFixture(t)
	expires := time.Date(2026, 12, 5, 9, 40, 0, 0, time.UTC)
	f.pairing.EXPECT().CreateCode(mock.Anything, "ada").
		Return(person.Issued{Text: "remember1:the-code", ExpiresAt: expires, Person: person.Person{ID: 3, Name: "ada"}}, nil).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/pairings", &rememberv1.CreatePairingRequest{Person: "ada"})

	answer := &rememberv1.CreatePairingResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, "remember1:the-code", answer.GetCode())
	assert.True(t, expires.Equal(answer.GetExpiresAt().AsTime()))
	assert.NotContains(t, f.Logs(), "the-code", "a pairing code is never logged")
}

func TestCreatePairingAnswersWhyTheServerCannotMakeACode(t *testing.T) {
	for err, want := range map[error]struct {
		code     api.Code
		sentence string
	}{
		person.ErrNetworkOff:                                     {api.NetworkOff, "the network of the server is off"},
		person.ErrPublicURLMissing:                               {api.PublicURLMissing, "the server has no public url"},
		fmt.Errorf("make a pairing code: %w", person.ErrNoOwner): {api.Unavailable, "the server has not made its owner yet: try again later"},
		fmt.Errorf("%w: a person is named with 1 to 64 bytes", person.ErrInvalidArgument): {
			api.InvalidArgument, "a person is named with 1 to 64 bytes",
		},
	} {
		f := newFixture(t)
		f.pairing.EXPECT().CreateCode(mock.Anything, "").Return(person.Issued{}, err).Once()

		rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/pairings", &rememberv1.CreatePairingRequest{})

		assert.Equal(t, want.sentence, apitest.Failed(t, rec, want.code).GetMessage(), err)
	}
}

func TestCreatePairingLogsAServerWithoutItsOwner(t *testing.T) {
	f := newFixture(t)
	f.pairing.EXPECT().CreateCode(mock.Anything, "").Return(person.Issued{}, fmt.Errorf("make a pairing code: %w", person.ErrNoOwner)).Once()

	f.Do(apitest.Owner, http.MethodPost, "/v1/admin/pairings", &rememberv1.CreatePairingRequest{})

	assert.Contains(t, f.Logs(), "make a pairing code: NO_OWNER")
}

func TestTheAdministrationIsNotServedOnTheNetwork(t *testing.T) {
	f := newFixture(t)

	rec := f.Do(apitest.Laptop, http.MethodPost, "/v1/admin/pairings", &rememberv1.CreatePairingRequest{})

	apitest.Failed(t, rec, api.NotFound)
}

func TestTheAdministrationServesTheAccountOfTheServerAloneOnTheSocket(t *testing.T) {
	f := newFixture(t)
	requests := []struct {
		method, target string
		body           proto.Message
	}{
		{http.MethodPost, "/v1/admin/pairings", &rememberv1.CreatePairingRequest{}},
		{http.MethodGet, "/v1/admin/people", nil},
		{http.MethodDelete, "/v1/admin/machines/7", nil},
		{http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{Person: "ada"}},
	}

	for _, r := range requests {
		rec := f.DoOn(apitest.Socket, apitest.Laptop, r.method, r.target, r.body)

		assert.Equal(t, "no route serves this path", apitest.Failed(t, rec, api.NotFound).GetMessage(), r.target)
	}
}

func TestListPeopleAnswersThePeopleWithTheirMachines(t *testing.T) {
	f := newFixture(t)
	joined := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f.directory.EXPECT().List(mock.Anything).Return([]person.Paired{
		{Person: person.Person{ID: 3, Name: "ada"}, Machines: []person.Machine{
			{ID: 7, PersonID: 3, Name: "laptop", PublicKey: []byte("a key"), JoinedAt: joined, LastSeenAt: joined.Add(time.Hour)},
			{ID: 8, PersonID: 3, Name: "desktop", PublicKey: []byte("another key"), JoinedAt: joined},
		}},
		{Person: person.Person{ID: 4, Name: "grace"}},
	}, nil).Once()

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/admin/people", nil)

	answer := &rememberv1.ListPeopleResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetPeople(), 2)
	ada := answer.GetPeople()[0]
	assert.Equal(t, "ada", ada.GetPerson().GetName())
	require.Len(t, ada.GetMachines(), 2)
	assert.Equal(t, uint64(7), ada.GetMachines()[0].GetId())
	assert.True(t, joined.Add(time.Hour).Equal(ada.GetMachines()[0].GetLastSeenAt().AsTime()))
	assert.Equal(t, "desktop", ada.GetMachines()[1].GetName())
	assert.Nil(t, ada.GetMachines()[1].GetLastSeenAt(), "a machine never seen")
	assert.Equal(t, "grace", answer.GetPeople()[1].GetPerson().GetName())
	assert.Empty(t, answer.GetPeople()[1].GetMachines())
}

func TestListPeopleFailsWhenTheDirectoryFails(t *testing.T) {
	f := newFixture(t)
	f.directory.EXPECT().List(mock.Anything).Return(nil, assert.AnError).Once()

	apitest.Failed(t, f.Do(apitest.Owner, http.MethodGet, "/v1/admin/people", nil), api.Internal)
}

func TestRemoveMachineRemovesTheMachineOfThePath(t *testing.T) {
	f := newFixture(t)
	f.directory.EXPECT().RemoveMachine(mock.Anything, int64(7)).Return(nil).Once()

	rec := f.Do(apitest.Owner, http.MethodDelete, "/v1/admin/machines/7", nil)

	apitest.Read(t, rec, &rememberv1.RemoveMachineResponse{})
}

func TestRemoveMachineAnswersWhyItRemovesNone(t *testing.T) {
	for err, want := range map[error]api.Code{
		fmt.Errorf("remove a machine: %w", person.ErrMachineNotFound):                                api.NotFound,
		fmt.Errorf("%w: the machine of the server itself is not removed", person.ErrInvalidArgument): api.InvalidArgument,
		assert.AnError: api.Internal,
	} {
		f := newFixture(t)
		f.directory.EXPECT().RemoveMachine(mock.Anything, int64(7)).Return(err).Once()

		apitest.Failed(t, f.Do(apitest.Owner, http.MethodDelete, "/v1/admin/machines/7", nil), want)
	}
}

func TestRemoveMachineAnswersNotFoundForAnIdOverThoseTheServerGives(t *testing.T) {
	f := newFixture(t)

	rec := f.Do(apitest.Owner, http.MethodDelete, fmt.Sprintf("/v1/admin/machines/%d", uint64(math.MaxUint64)), nil)

	assert.Equal(t, "the server knows no machine of this id", apitest.Failed(t, rec, api.NotFound).GetMessage())
}

func TestRestoreWritesTheRecordsIntoTheMemoryOfThePerson(t *testing.T) {
	f := newFixture(t)
	golang := project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	f.directory.EXPECT().Find(mock.Anything, "ada").Return(person.Person{ID: 3, Name: "ada"}, nil).Once()
	f.records.EXPECT().Restore(mock.Anything, int64(3), []records.Restored{
		{
			Ref: "old", Kind: store.KindFact, Project: golang, Level: records.LevelOrganization, CreatedAt: written,
			Text: "the tests run with go test", Nature: records.NaturePitfall, Origin: records.OriginObserved,
			State: records.StateReplaced, Why: "it was so", ReplacedByRef: "new",
		},
		{
			Ref: "new", Kind: store.KindFact, Level: records.LevelUser, CreatedAt: written,
			Text: "the tests run with make test", Nature: records.NatureRule, Origin: records.OriginSaidByUser,
		},
		{
			Kind: store.KindJournalEntry, Project: golang, CreatedAt: written, Text: "ran the tests",
			Session: records.SessionKey{Agent: "claude-code", ID: "s-1"}, Genre: records.GenreResearch,
		},
	}).Return([]int64{101, 102, 103}, nil).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{
		Person: "ada",
		Records: []*rememberv1.RestoredRecord{
			{
				Ref: "old", Kind: rememberv1.Kind_KIND_FACT,
				Project: &rememberv1.ProjectRef{Key: golang.Key, Organization: golang.Organization, Name: golang.Name},
				Level:   rememberv1.Level_LEVEL_ORGANIZATION, CreatedAt: timestamppb.New(written),
				Text: "the tests run with go test", Nature: rememberv1.FactNature_FACT_NATURE_PITFALL,
				Origin: rememberv1.FactOrigin_FACT_ORIGIN_OBSERVED, State: rememberv1.FactState_FACT_STATE_REPLACED,
				Why: "it was so", ReplacedByRef: "new",
			},
			{
				Ref: "new", Kind: rememberv1.Kind_KIND_FACT, Level: rememberv1.Level_LEVEL_USER,
				CreatedAt: timestamppb.New(written), Text: "the tests run with make test",
				Nature: rememberv1.FactNature_FACT_NATURE_RULE, Origin: rememberv1.FactOrigin_FACT_ORIGIN_SAID_BY_USER,
			},
			{
				Kind:      rememberv1.Kind_KIND_JOURNAL_ENTRY,
				Project:   &rememberv1.ProjectRef{Key: golang.Key, Organization: golang.Organization, Name: golang.Name},
				CreatedAt: timestamppb.New(written), Text: "ran the tests", SessionId: "s-1", Agent: "claude-code",
				Genre: rememberv1.JournalGenre_JOURNAL_GENRE_RESEARCH,
			},
		},
	})

	answer := &rememberv1.RestoreResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, []uint64{101, 102, 103}, answer.GetIds())
	assert.NotContains(t, f.Logs(), "the tests run", "what a record holds is never logged")
}

func TestRestoreAnswersNotFoundForAPersonTheServerDoesNotKnow(t *testing.T) {
	f := newFixture(t)
	f.directory.EXPECT().Find(mock.Anything, "nobody").Return(person.Person{}, fmt.Errorf("find a person: %w", person.ErrPersonNotFound)).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{Person: "nobody"})

	assert.Equal(t, "the server knows no person of this name", apitest.Failed(t, rec, api.NotFound).GetMessage())
}

func TestRestoreRefusesARecordTheRecordsRefuse(t *testing.T) {
	f := newFixture(t)
	f.directory.EXPECT().Find(mock.Anything, "ada").Return(person.Person{ID: 3, Name: "ada"}, nil).Once()
	f.records.EXPECT().Restore(mock.Anything, int64(3), mock.Anything).
		Return(nil, fmt.Errorf("records[0]: %w: the record has no text", records.ErrInvalidRestore)).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{
		Person: "ada", Records: []*rememberv1.RestoredRecord{{Kind: rememberv1.Kind_KIND_THREAD, CreatedAt: timestamppb.New(written)}},
	})

	assert.Equal(t, "records[0]: the record has no text", apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestRestoreRefusesMoreRecordsThanItWrites(t *testing.T) {
	f := newFixture(t)
	rs := make([]*rememberv1.RestoredRecord, records.RestoreLimit+1)
	for i := range rs {
		rs[i] = &rememberv1.RestoredRecord{Kind: rememberv1.Kind_KIND_THREAD, Text: "t"}
	}

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{Person: "ada", Records: rs})

	assert.Equal(t, "a restore writes 500 records at most, not 501", apitest.Failed(t, rec, api.PayloadTooLarge).GetMessage())
}

func TestRestoreRefusesARecordWhoseDateDoesNotRead(t *testing.T) {
	f := newFixture(t)
	body, err := proto.Marshal(&rememberv1.RestoreRequest{Person: "ada", Records: []*rememberv1.RestoredRecord{
		{Kind: rememberv1.Kind_KIND_THREAD, Text: "t", CreatedAt: timestamppb.New(written)},
		{Kind: rememberv1.Kind_KIND_THREAD, Text: "t", CreatedAt: &timestamppb.Timestamp{Seconds: math.MaxInt64}},
	}})
	require.NoError(t, err)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/admin/restore", bytes.NewReader(body))
	r.Header.Set("Content-Type", api.ContentTypeProtobuf)

	rec := f.Serve(apitest.Owner, r)

	assert.Equal(t, "the field records[1].created_at is not a valid time", apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestRestoreFailsWhenTheRecordsFail(t *testing.T) {
	f := newFixture(t)
	f.directory.EXPECT().Find(mock.Anything, "ada").Return(person.Person{ID: 3, Name: "ada"}, nil).Once()
	f.records.EXPECT().Restore(mock.Anything, int64(3), mock.Anything).Return(nil, assert.AnError).Once()

	rec := f.Do(apitest.Owner, http.MethodPost, "/v1/admin/restore", &rememberv1.RestoreRequest{Person: "ada"})

	apitest.Failed(t, rec, api.Internal)
}
