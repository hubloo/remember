package api_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/api"
)

// The sentinels of the domains of the tests.
var (
	errNoRecall      = errors.New("NO_RECALL")
	errUnknownPerson = errors.New("UNKNOWN_PERSON")
	errNoRows        = errors.New("NO_ROWS")
	errNetworkOff    = errors.New("NETWORK_OFF")
)

// codedError is an error of a domain that tells its sentinel itself.
type codedError struct{ code string }

func (e codedError) Error() string { return "coded " + e.code }

func (e codedError) Is(target error) bool { return target.Error() == e.code }

// sliceError is an error that cannot be compared.
type sliceError []string

func (e sliceError) Error() string { return "SLICE" }

func TestTheStatusOfEachCodeIsThatOfTheTableOfTheAPI(t *testing.T) {
	for code, status := range map[api.Code]int{
		api.InvalidArgument:   http.StatusBadRequest,
		api.Unauthenticated:   http.StatusUnauthorized,
		api.PairingRefused:    http.StatusUnauthorized,
		api.NotFound:          http.StatusNotFound,
		api.MethodNotAllowed:  http.StatusMethodNotAllowed,
		api.NetworkOff:        http.StatusConflict,
		api.PublicURLMissing:  http.StatusConflict,
		api.BaseURLRefused:    http.StatusBadRequest,
		api.BaseURLUnresolved: http.StatusBadRequest,
		api.PayloadTooLarge:   http.StatusRequestEntityTooLarge,
		api.RateLimited:       http.StatusTooManyRequests,
		api.Internal:          http.StatusInternalServerError,
		api.Unavailable:       http.StatusServiceUnavailable,
		api.Code("TEAPOT"):    http.StatusInternalServerError,
	} {
		assert.Equal(t, status, code.Status(), code)
	}
}

func TestAnErrorIsAnsweredWithTheCodeItsDomainGave(t *testing.T) {
	registry, err := api.NewRegistry([]api.ErrorCode{
		{Err: errNoRecall, Code: api.NotFound},
		{Err: errUnknownPerson, Code: api.NotFound, Message: "no person goes by this name"},
		{Err: errNetworkOff, Code: api.NetworkOff},
	})
	require.NoError(t, err)

	for _, c := range []struct {
		err      error
		code     api.Code
		sentence string
	}{
		{fmt.Errorf("read the recall: no recall for the turn: %w", errNoRecall), api.NotFound, "read the recall: no recall for the turn"},
		{fmt.Errorf("%w: no recall for the turn", errNoRecall), api.NotFound, "no recall for the turn"},
		{fmt.Errorf("turns[3]: %w: no recall for the turn", errNoRecall), api.NotFound, "turns[3]: no recall for the turn"},
		{errNoRecall, api.NotFound, "not found"},
		{fmt.Errorf("restore: %w", errUnknownPerson), api.NotFound, "no person goes by this name"},
		{fmt.Errorf("make a code: %w", errNetworkOff), api.NetworkOff, "make a code"},
		{fmt.Errorf("make a code \xff: %w", errNetworkOff), api.NetworkOff, "make a code �"},
		{fmt.Errorf("the public key is not a P-256 key: %w", api.ErrInvalidArgument), api.InvalidArgument, "the public key is not a P-256 key"},
		{fmt.Errorf("51 ids, over the 50 of a request: %w", api.ErrPayloadTooLarge), api.PayloadTooLarge, "51 ids, over the 50 of a request"},
	} {
		code, sentence, found := registry.Find(c.err)

		assert.True(t, found, c.err)
		assert.Equal(t, c.code, code, c.err)
		assert.Equal(t, c.sentence, sentence, c.err)
	}
}

func TestTheOutermostSentinelOfAnErrorGivesItsCode(t *testing.T) {
	registry, err := api.NewRegistry([]api.ErrorCode{
		{Err: errNoRows, Code: api.InvalidArgument},
		{Err: errUnknownPerson, Code: api.NotFound},
		{Err: errNetworkOff, Code: api.NetworkOff},
	})
	require.NoError(t, err)

	for _, c := range []struct {
		err  error
		code api.Code
	}{
		{fmt.Errorf("restore: %w: %w", errUnknownPerson, fmt.Errorf("read: %w", errNoRows)), api.NotFound},
		{errors.Join(nil, fmt.Errorf("read: %w", errNoRows), errNetworkOff), api.NetworkOff},
		{fmt.Errorf("restore: %w", codedError{code: "UNKNOWN_PERSON"}), api.NotFound},
	} {
		code, _, found := registry.Find(c.err)

		assert.True(t, found, c.err)
		assert.Equal(t, c.code, code, c.err)
	}
}

func TestAnErrorNoDomainGaveHasNoCode(t *testing.T) {
	registry, err := api.NewRegistry([]api.ErrorCode{{Err: errNoRecall, Code: api.NotFound}})
	require.NoError(t, err)

	for _, err := range []error{
		fmt.Errorf("read the recall: %w", errNoRows),
		errors.Join(errNoRows, nil),
		codedError{code: "NO_ROWS"},
	} {
		_, _, found := registry.Find(err)

		assert.False(t, found, err)
	}
}

func TestTheErrorCodesOfTheDomainsAreChecked(t *testing.T) {
	for _, c := range []struct {
		codes   []api.ErrorCode
		refusal string
	}{
		{[]api.ErrorCode{{Code: api.NotFound}}, "an error code NOT_FOUND without its sentinel"},
		{[]api.ErrorCode{{Err: sliceError{}, Code: api.NotFound}}, `the sentinel "SLICE" cannot be compared`},
		{[]api.ErrorCode{{Err: errNoRecall, Code: "TEAPOT"}}, `the sentinel "NO_RECALL" has the code "TEAPOT", which the API does not know`},
		{
			[]api.ErrorCode{{Err: errNoRecall, Code: api.NotFound}, {Err: errNoRecall, Code: api.InvalidArgument}},
			`the sentinel "NO_RECALL" is given two answers, NOT_FOUND and INVALID_ARGUMENT`,
		},
		{
			[]api.ErrorCode{{Err: api.ErrInvalidArgument, Code: api.NotFound}},
			`the sentinel "INVALID_ARGUMENT" is given two answers, INVALID_ARGUMENT and NOT_FOUND`,
		},
	} {
		_, err := api.NewRegistry(c.codes)

		require.EqualError(t, err, c.refusal)
	}

	same := api.ErrorCode{Err: errNoRecall, Code: api.NotFound}
	_, err := api.NewRegistry([]api.ErrorCode{same, same})
	require.NoError(t, err, "a sentinel given the same answer twice")
}
