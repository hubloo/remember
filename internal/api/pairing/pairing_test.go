package pairing_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/api/pairing"
	"github.com/hubloo/remember/internal/person"
	personmocks "github.com/hubloo/remember/internal/person/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// fixture is the API serving PairingService on the mock of the pairing.
type fixture struct {
	*apitest.Server
	pairing *personmocks.Pairing
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{pairing: personmocks.NewPairing(t)}
	f.Server = apitest.New(t, pairing.Module, fx.Provide(func() person.Pairing { return f.pairing }))
	return f
}

// request is a join of a machine, which names a key other than the one apitest.Joiner proved.
var request = &rememberv1.JoinRequest{
	CodeId: "c0de", Secret: []byte("the secret of the code"), MachineName: "laptop", PublicKey: []byte("the key of the body"),
}

func TestJoinHandsThePairingTheKeyTheTransportProvedApartFromTheKeyOfTheBody(t *testing.T) {
	f := newFixture(t)
	joined := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	want := person.JoinRequest{
		CodeID: "c0de", Secret: []byte("the secret of the code"), MachineName: "laptop",
		PublicKey: []byte("the key of the body"), ProvedKey: apitest.Joiner.Key,
	}
	f.pairing.EXPECT().Join(mock.Anything, want).Return(person.Joined{
		Person:  person.Person{ID: 3, Name: "ada"},
		Machine: person.Machine{ID: 7, PersonID: 3, Name: "laptop", PublicKey: apitest.Joiner.Key, JoinedAt: joined},
	}, nil).Once()

	rec := f.Do(apitest.Joiner, http.MethodPost, "/v1/join", request)

	answer := &rememberv1.JoinResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, uint64(3), answer.GetPerson().GetId())
	assert.Equal(t, "ada", answer.GetPerson().GetName())
	assert.Equal(t, uint64(7), answer.GetMachine().GetId())
	assert.Equal(t, "laptop", answer.GetMachine().GetName())
	assert.NotEmpty(t, answer.GetMachine().GetKeyId())
	assert.True(t, joined.Equal(answer.GetMachine().GetJoinedAt().AsTime()))
	assert.NotContains(t, f.Logs(), "the secret of the code")
}

func TestJoinRefusesAJoinAlike(t *testing.T) {
	f := newFixture(t)
	f.pairing.EXPECT().Join(mock.Anything, mock.Anything).Return(person.Joined{}, person.ErrPairingRefused).Once()

	rec := f.Do(apitest.Joiner, http.MethodPost, "/v1/join", request)

	assert.Equal(t, "the pairing is refused", apitest.Failed(t, rec, api.PairingRefused).GetMessage())
}

func TestJoinTellsTheHolderOfTheCodeThatItsKeyIsRegistered(t *testing.T) {
	f := newFixture(t)
	f.pairing.EXPECT().Join(mock.Anything, mock.Anything).
		Return(person.Joined{}, fmt.Errorf("%w: %w", person.ErrPairingRefused, person.ErrKeyRegistered)).Once()

	rec := f.Do(apitest.Joiner, http.MethodPost, "/v1/join", request)

	assert.Equal(t, "the public key is registered already, or was removed: join again with a new key",
		apitest.Failed(t, rec, api.PairingRefused).GetMessage())
}

func TestJoinRefusesARequestThatIsNotValid(t *testing.T) {
	f := newFixture(t)
	f.pairing.EXPECT().Join(mock.Anything, mock.Anything).
		Return(person.Joined{}, fmt.Errorf("%w: the public key is not the SubjectPublicKeyInfo of a P-256 key", person.ErrInvalidArgument)).Once()

	rec := f.Do(apitest.Joiner, http.MethodPost, "/v1/join", request)

	assert.Equal(t, "the public key is not the SubjectPublicKeyInfo of a P-256 key",
		apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestJoinFailsWhenThePairingFails(t *testing.T) {
	f := newFixture(t)
	f.pairing.EXPECT().Join(mock.Anything, mock.Anything).Return(person.Joined{}, assert.AnError).Once()

	rec := f.Do(apitest.Joiner, http.MethodPost, "/v1/join", request)

	apitest.Failed(t, rec, api.Internal)
}

func TestJoinIsServedToTheMachinesJoiningAlone(t *testing.T) {
	f := newFixture(t)

	apitest.Failed(t, f.Do(apitest.Laptop, http.MethodPost, "/v1/join", request), api.PairingRefused)
	apitest.Failed(t, f.Do(apitest.Owner, http.MethodPost, "/v1/join", request), api.NotFound)
}
