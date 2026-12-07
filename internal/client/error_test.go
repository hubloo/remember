package client_test

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// answering serves the version, and answers every other request with answer.
func answering(answer http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", version)
	mux.Handle("/", answer)
	return mux
}

// searchAt returns what a search gets from a server that answers with answer, over the Unix
// socket, in the encoding of options.
func searchAt(t *testing.T, answer http.HandlerFunc, options ...client.Option) (*rememberv1.SearchResponse, error) {
	t.Helper()
	home := newHome(t)
	serveSocket(t, home, answering(answer))
	c, err := client.New(home, machineKeys(home), options...)
	require.NoError(t, err)
	return c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
}

func TestTheCodeOfAnErrorIsItsSentinel(t *testing.T) {
	for _, tc := range []struct {
		status   int
		code     string
		sentinel error
	}{
		{http.StatusBadRequest, "INVALID_ARGUMENT", client.ErrInvalidArgument},
		{http.StatusUnauthorized, "UNAUTHENTICATED", client.ErrUnauthenticated},
		{http.StatusUnauthorized, "PAIRING_REFUSED", client.ErrPairingRefused},
		{http.StatusNotFound, "NOT_FOUND", client.ErrNotFound},
		{http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", client.ErrMethodNotAllowed},
		{http.StatusConflict, "NETWORK_OFF", client.ErrNetworkOff},
		{http.StatusConflict, "PUBLIC_URL_MISSING", client.ErrPublicURLMissing},
		{http.StatusBadRequest, "BASE_URL_REFUSED", client.ErrBaseURLRefused},
		{http.StatusBadRequest, "BASE_URL_UNRESOLVED", client.ErrBaseURLUnresolved},
		{http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", client.ErrPayloadTooLarge},
		{http.StatusTooManyRequests, "RATE_LIMITED", client.ErrRateLimited},
		{http.StatusInternalServerError, "INTERNAL", client.ErrInternal},
		{http.StatusServiceUnavailable, "UNAVAILABLE", client.ErrUnavailable},
	} {
		_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, tc.status, tc.code, "what went wrong")
		})

		require.ErrorIs(t, err, tc.sentinel, tc.code)
		var answered *client.Error
		require.ErrorAs(t, err, &answered)
		assert.Equal(t, client.Error{Status: tc.status, Code: tc.code, Message: "what went wrong"}, *answered)
		assert.Equal(t, "POST /v1/search: "+tc.code+" ("+strconv.Itoa(tc.status)+"): what went wrong", err.Error())
		require.NotErrorIs(t, err, client.ErrUnreachable)
	}
}

func TestAnErrorIsReadInProtobufToo(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, protobufType, r.Header.Get("Accept"))
		writeError(w, r, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "50 ids at most")
	}, client.WithProtobuf())

	require.ErrorIs(t, err, client.ErrPayloadTooLarge)
	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, "50 ids at most", answered.Message)
}

func TestAnErrorKeepsTheKindOfTheRecordItNames(t *testing.T) {
	for name, options := range map[string][]client.Option{"json": nil, "protobuf": {client.WithProtobuf()}} {
		_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
			writeMessage(w, r, http.StatusNotFound, &rememberv1.Error{Code: "NOT_FOUND", Message: "no fact", Kind: rememberv1.Kind_KIND_THREAD})
		}, options...)

		require.ErrorIs(t, err, client.ErrNotFound, name)
		var answered *client.Error
		require.ErrorAs(t, err, &answered, name)
		assert.Equal(t, client.Error{Status: http.StatusNotFound, Code: "NOT_FOUND", Message: "no fact", Kind: rememberv1.Kind_KIND_THREAD}, *answered, name)
	}
}

func TestAnAnswerWithoutAnErrorTakesTheCodeOfItsStatus(t *testing.T) {
	for status, sentinel := range map[int]error{
		http.StatusBadRequest:            client.ErrInvalidArgument,
		http.StatusUnauthorized:          client.ErrUnauthenticated,
		http.StatusNotFound:              client.ErrNotFound,
		http.StatusMethodNotAllowed:      client.ErrMethodNotAllowed,
		http.StatusRequestEntityTooLarge: client.ErrPayloadTooLarge,
		http.StatusTooManyRequests:       client.ErrRateLimited,
		http.StatusInternalServerError:   client.ErrInternal,
		http.StatusServiceUnavailable:    client.ErrUnavailable,
	} {
		_, err := searchAt(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })

		require.ErrorIs(t, err, sentinel, status)
		var answered *client.Error
		require.ErrorAs(t, err, &answered)
		assert.Equal(t, status, answered.Status)
		assert.Equal(t, sentinel.Error(), answered.Code)
		assert.Empty(t, answered.Message)
	}
}

func TestAnErrorInAnotherMediaTypeTakesTheCodeOfItsStatus(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"code":"INTERNAL","message":"read me"}`, http.StatusNotFound)
	})

	require.ErrorIs(t, err, client.ErrNotFound)
	assert.NotContains(t, err.Error(), "read me", "a body in another media type is not read")
}

func TestACodeTheClientDoesNotKnowWrapsNoSentinel(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusConflict, "SOMETHING_NEW", "a newer server says so")
	})

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, "SOMETHING_NEW", answered.Code)
	require.NoError(t, answered.Unwrap())
	require.NotErrorIs(t, err, client.ErrInvalidArgument)
}

func TestAStatusWithoutACodeOfItsOwnIsNamedByItsNumber(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, "HTTP_418", answered.Code)
	assert.Equal(t, "POST /v1/search: HTTP_418 (418)", err.Error())
}

func TestACodeThatIsNoCodeIsLeftOut(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusBadRequest, "not a code\nat all", "the sentence stays")
	})

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, client.Error{Status: http.StatusBadRequest, Code: "INVALID_ARGUMENT", Message: "the sentence stays"}, *answered)
}

func TestTheSentenceOfAnErrorIsOneShortLine(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "first line\n\tsecond line "+strings.Repeat("é", 400))
	})

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.True(t, strings.HasPrefix(answered.Message, "first line second line éé"))
	assert.Equal(t, 300, utf8.RuneCountInString(answered.Message))
	assert.True(t, strings.HasSuffix(answered.Message, "…"))
}

func TestTheSentenceOfAnErrorHoldsPrintableCharactersAlone(t *testing.T) {
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "the \x1b[2Jserver\u202e failed\x00 \u00a0to answer")
	})

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, "the [2Jserver failed to answer", answered.Message)
}

func TestARedirectIsNotFollowed(t *testing.T) {
	var followed atomic.Bool
	_, err := searchAt(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})

	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, "HTTP_302", answered.Code)
	assert.False(t, followed.Load())
}

func TestAnAnswerItCannotReadIsUnexpected(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"not JSON": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", jsonType)
			_, _ = w.Write([]byte(`{"results": "the secret of the answer"`))
		},
		"not protobuf": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", protobufType)
			_, _ = w.Write([]byte{0xff, 0xff, 0xff})
		},
		"too large": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", jsonType)
			_, _ = w.Write(bytes.Repeat([]byte(" "), 32<<20+1))
		},
	} {
		_, err := searchAt(t, answer)

		require.ErrorIs(t, err, client.ErrUnexpectedAnswer, name)
		assert.NotContains(t, err.Error(), "secret", name)
	}
}

func TestAnAnswerIsReadInItsOwnMediaType(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"protobuf to a client of JSON": func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Accept", protobufType)
			writeMessage(w, r, http.StatusOK, &rememberv1.SearchResponse{Results: []*rememberv1.SearchResult{{Id: 7}}})
		},
		"JSON without its media type": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"results": [{"id": "7", "added_by_a_newer_server": true}]}`))
		},
		"JSON with a parameter": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"results": [{"id": "7"}], "added_by_a_newer_server": 1}`))
		},
	} {
		got, err := searchAt(t, answer)

		require.NoError(t, err, name)
		require.Len(t, got.GetResults(), 1, name)
		assert.Equal(t, uint64(7), got.GetResults()[0].GetId(), name)
	}
}

func TestAnEmptyAnswerIsTheEmptyMessage(t *testing.T) {
	got, err := searchAt(t, func(http.ResponseWriter, *http.Request) {})

	require.NoError(t, err)
	assert.Empty(t, got.GetResults())
}

func TestAMachineRemovedSinceItsLastCallIsUnauthenticated(t *testing.T) {
	home := newHome(t)
	n := newNetwork(t, answering(func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.SearchResponse{})
	}))
	n.pairHome(t, home)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
	require.NoError(t, err)
	n.paired.Store(nil)

	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

	require.ErrorIs(t, err, client.ErrUnauthenticated)
	require.NotErrorIs(t, err, client.ErrUnreachable)
}

func TestARequestWithoutTheSessionItNamesIsNotSent(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, counting(&reached))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, endErr := c.EndSession(t.Context(), &rememberv1.EndSessionRequest{TurnCount: 2})
	_, recallErr := c.GetRecall(t.Context(), &rememberv1.GetRecallRequest{TurnIndex: 2})

	require.ErrorIs(t, endErr, client.ErrInvalidArgument)
	require.ErrorIs(t, recallErr, client.ErrInvalidArgument)
	assert.Zero(t, reached.Load())
}

func TestCredentialsWithoutTheirTypeAreNotSent(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, counting(&reached))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, setErr := c.SetCredentials(t.Context(), &rememberv1.SetCredentialsRequest{Key: "sk-example"})
	_, removeErr := c.RemoveCredentials(t.Context(), &rememberv1.RemoveCredentialsRequest{})

	require.ErrorIs(t, setErr, client.ErrInvalidArgument)
	require.ErrorIs(t, removeErr, client.ErrInvalidArgument)
	assert.NotContains(t, setErr.Error(), "sk-example")
	assert.Zero(t, reached.Load())
}

func TestAnErrorOfCredentialsNeverHoldsTheKey(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, answering(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the base URL is plain http to another machine")
	}))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, refused := c.SetCredentials(t.Context(), &rememberv1.SetCredentialsRequest{
		Type: "claude-code", Key: "sk-example", BaseUrl: "http://gateway.example.com",
	})
	_, unencodable := c.SetCredentials(t.Context(), &rememberv1.SetCredentialsRequest{Type: "claude-code", Key: "sk-example\xff"})

	require.ErrorIs(t, refused, client.ErrInvalidArgument)
	assert.NotContains(t, refused.Error(), "sk-example")
	require.ErrorContains(t, unencodable, "PUT /v1/credentials/{type}: encode the request")
	assert.NotContains(t, unencodable.Error(), "sk-example")
	assert.Equal(t, int32(1), reached.Load())
}

func TestARequestItCannotEncodeIsNotSent(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, answering(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "\xff"})

	require.ErrorContains(t, err, "POST /v1/search: encode the request")
	require.NotErrorIs(t, err, client.ErrUnreachable)
	assert.Zero(t, reached.Load())
}

func TestATurnItCannotSendIsInvalidAndNothingIsSent(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, answering(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.SubmitTurns(t.Context(), &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{
		{SessionId: "s-1", TurnIndex: 1, UserMessage: "run the tests"},
		{SessionId: "s-1", TurnIndex: 2, Actions: []*rememberv1.Action{{Tool: "Bash", Output: "half a rune \xe2\x82"}}},
	}})

	require.ErrorIs(t, err, client.ErrInvalidTurn)
	require.ErrorContains(t, err, "POST /v1/turns: INVALID_TURN: the turn 1 of the request")
	require.NotErrorIs(t, err, client.ErrUnreachable)
	assert.NotContains(t, err.Error(), "half a rune")
	assert.Zero(t, reached.Load())
}
