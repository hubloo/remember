package credentials_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	credentialsapi "github.com/hubloo/remember/internal/api/credentials"
	"github.com/hubloo/remember/internal/credential"
	credentialmocks "github.com/hubloo/remember/internal/credential/mocks"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// fixture is the API serving CredentialsService on the mock of the keeper.
type fixture struct {
	*apitest.Server
	keeper *credentialmocks.Keeper
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{keeper: credentialmocks.NewKeeper(t)}
	f.Server = apitest.New(t, credentialsapi.Module, fx.Provide(func() credential.Keeper { return f.keeper }))
	return f
}

// key is the key of the requests of the tests, which no answer nor log may hold.
const key = "sk-example-key-of-a-person"

func TestSetKeepsTheCredentialsForThePersonOfTheCaller(t *testing.T) {
	for _, tt := range []struct {
		caller  string
		id      transport.Identity
		changed bool
	}{{"laptop", apitest.Laptop, true}, {"owner", apitest.Owner, false}} {
		t.Run(tt.caller, func(t *testing.T) {
			f := newFixture(t)
			id := tt.id
			f.keeper.EXPECT().Set(mock.Anything, id.Machine.PersonID, id.Machine.ID, credential.ClaudeCode,
				credential.Credentials{Key: key, BaseURL: "https://gateway.example.com"}).Return(tt.changed, nil).Once()

			rec := f.Do(id, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
				Key: key, BaseUrl: "https://gateway.example.com",
			})

			answer := &rememberv1.SetCredentialsResponse{}
			apitest.Read(t, rec, answer)
			assert.Equal(t, tt.changed, answer.GetChanged())
			assert.NotContains(t, rec.Body.String(), key)
			assert.NotContains(t, f.Logs(), key)
		})
	}
}

func TestSetTakesTheTypeOfItsPath(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, credential.Credentials{Key: key}).Return(true, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
		Type: "codex", Key: key,
	})

	apitest.Read(t, rec, &rememberv1.SetCredentialsResponse{})
}

func TestSetRefusesCredentialsTheKeeperRefusesWithoutQuotingThem(t *testing.T) {
	tests := []struct {
		name string
		err  error
		says string
	}{
		{
			"an agent of no credentials", fmt.Errorf("the server takes the credentials of claude-code alone: %w", credential.ErrUnknownAgent),
			"the server takes the credentials of claude-code alone",
		},
		{"an empty key", fmt.Errorf("no key given: %w", secret.ErrEmptyKey), "the key is empty"},
		{
			"a key that is no key", fmt.Errorf("a key holding white space or a control character: %w", secret.ErrInvalidKey),
			"a key holding white space or a control character",
		},
		{
			"a base URL of no API", fmt.Errorf("a base URL that is not an http or https URL: %w", credential.ErrInvalidBaseURL),
			"a base URL that is not an http or https URL",
		},
		{"a base URL in clear", fmt.Errorf("a base URL in plain http: %w", credential.ErrBaseURLInClear), "a base URL in plain http"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, mock.Anything).Return(false, tt.err).Once()

			rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
				Key: key, BaseUrl: "http://gateway.example.com",
			})

			assert.Equal(t, tt.says, apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
			assert.NotContains(t, rec.Body.String(), key)
			assert.NotContains(t, rec.Body.String(), "gateway.example.com")
			assert.NotContains(t, f.Logs(), key)
		})
	}
}

func TestSetRefusesABaseURLThatLeadsToTheNetworksOfTheServerWithACodeOfItsOwn(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, mock.Anything).Return(false,
		fmt.Errorf("a base URL whose host resolves to an address of the networks of the server: %w", credential.ErrBaseURLRefused)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
		Key: key, BaseUrl: "https://gateway.example.com",
	})

	assert.Equal(t, "a base URL whose host resolves to an address of the networks of the server",
		apitest.Failed(t, rec, api.BaseURLRefused).GetMessage())
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.NotContains(t, rec.Body.String(), "gateway.example.com")
}

func TestSetRefusesABaseURLWhoseHostDoesNotResolveWithACodeOfItsOwn(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, mock.Anything).Return(false,
		fmt.Errorf("a base URL whose host the server cannot resolve: %w", credential.ErrBaseURLUnresolved)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
		Key: key, BaseUrl: "https://gateway.example.com",
	})

	assert.Equal(t, "a base URL whose host the server cannot resolve",
		apitest.Failed(t, rec, api.BaseURLUnresolved).GetMessage())
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.NotContains(t, rec.Body.String(), "gateway.example.com")
}

func TestSetRefusesCredentialsWhoseMachineWasRemovedMeanwhileAsFromNoOneTheServerKnows(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, mock.Anything).Return(false,
		fmt.Errorf("the machine that gave the credentials was removed meanwhile: %w", credential.ErrMachineRemoved)).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{Key: key})

	assert.Equal(t, "the machine was removed: the credentials it gave are not kept",
		apitest.Failed(t, rec, api.Unauthenticated).GetMessage())
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.NotContains(t, rec.Body.String(), key)
}

func TestSetFailsWithoutTheKeyWhenTheKeeperFails(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, mock.Anything).
		Return(false, errors.New("keep the credentials: the database is closed")).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{Key: key})

	apitest.Failed(t, rec, api.Internal)
	assert.NotContains(t, rec.Body.String(), key)
	assert.NotContains(t, f.Logs(), key)
}

func TestSetRefusesARequestOverItsLimit(t *testing.T) {
	f := newFixture(t)

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
		Key: strings.Repeat("k", credentialsapi.MaxRequest),
	})

	apitest.Failed(t, rec, api.PayloadTooLarge)
}

func TestSetTakesTheLongestKeyAndBaseURL(t *testing.T) {
	f := newFixture(t)
	long := credential.Credentials{
		Key:     strings.Repeat("k", secret.MaxKeySize),
		BaseURL: "https://gateway.example.com/" + strings.Repeat("p", credential.MaxBaseURLSize-len("https://gateway.example.com/")),
	}
	f.keeper.EXPECT().Set(mock.Anything, int64(3), apitest.Laptop.Machine.ID, credential.ClaudeCode, long).Return(true, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodPut, "/v1/credentials/claude-code", &rememberv1.SetCredentialsRequest{
		Key: long.Key, BaseUrl: long.BaseURL,
	})

	apitest.Read(t, rec, &rememberv1.SetCredentialsResponse{})
}

func TestRemoveForgetsTheCredentialsOfThePersonOfTheCaller(t *testing.T) {
	for _, removed := range []bool{true, false} {
		t.Run(fmt.Sprintf("removed %t", removed), func(t *testing.T) {
			f := newFixture(t)
			f.keeper.EXPECT().Remove(mock.Anything, int64(3), credential.ClaudeCode).Return(removed, nil).Once()

			rec := f.Do(apitest.Laptop, http.MethodDelete, "/v1/credentials/claude-code", nil)

			answer := &rememberv1.RemoveCredentialsResponse{}
			apitest.Read(t, rec, answer)
			assert.Equal(t, removed, answer.GetChanged())
		})
	}
}

func TestRemoveRefusesAnAgentOfNoCredentials(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().Remove(mock.Anything, int64(3), "codex").
		Return(false, fmt.Errorf("the server takes the credentials of claude-code alone: %w", credential.ErrUnknownAgent)).Once()

	rec := f.Do(apitest.Laptop, http.MethodDelete, "/v1/credentials/codex", nil)

	assert.Equal(t, "the server takes the credentials of claude-code alone", apitest.Failed(t, rec, api.InvalidArgument).GetMessage())
}

func TestListAnswersWhereTheCredentialsOfThePersonOfTheCallerStand(t *testing.T) {
	f := newFixture(t)
	set := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	failed := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	f.keeper.EXPECT().List(mock.Anything, int64(3)).Return([]credential.Status{{
		Agent: credential.ClaudeCode, Own: true, SetAt: set, Host: "gateway.example.com",
		FailedAt: failed, Failure: credential.FailureUnreachable,
	}}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/credentials", nil)

	answer := &rememberv1.ListCredentialsResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetCredentials(), 1)
	c := answer.GetCredentials()[0]
	assert.Equal(t, "claude-code", c.GetType())
	assert.True(t, c.GetOwn())
	assert.True(t, set.Equal(c.GetSince().AsTime()))
	assert.True(t, failed.Equal(c.GetFailedAt().AsTime()))
	assert.Equal(t, "UNREACHABLE", c.GetFailure())
	assert.Equal(t, "gateway.example.com", c.GetBaseUrlHost(), "the host alone")
	assert.NotContains(t, rec.Body.String(), "sk-")
}

func TestListAnswersTheServersOwnWithoutTimes(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().List(mock.Anything, int64(1)).Return([]credential.Status{{Agent: credential.ClaudeCode}}, nil).Once()

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/credentials", nil)

	answer := &rememberv1.ListCredentialsResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetCredentials(), 1)
	c := answer.GetCredentials()[0]
	assert.False(t, c.GetOwn())
	assert.Nil(t, c.GetSince())
	assert.Nil(t, c.GetFailedAt())
	assert.Empty(t, c.GetFailure())
	assert.Empty(t, c.GetBaseUrlHost())
}

func TestListFailsWhenTheKeeperFails(t *testing.T) {
	f := newFixture(t)
	f.keeper.EXPECT().List(mock.Anything, int64(3)).Return(nil, errors.New("list the credentials: the database is closed")).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/credentials", nil)

	apitest.Failed(t, rec, api.Internal)
}
