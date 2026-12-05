package api_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/api"
)

// lines returns the lines a logger wrote, each a JSON object.
func lines(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		fields := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(line), &fields), line)
		out = append(out, fields)
	}
	return out
}

// answered returns the lines of the requests answered.
func answered(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range lines(t, logs) {
		if line["message"] == "answer a request" {
			out = append(out, line)
		}
	}
	return out
}

func TestEachRequestIsLoggedWithoutWhatItHolds(t *testing.T) {
	spy, route := turns(1 << 20)
	s := newServer(t, []api.Route{route})

	serve(s.network, laptop, request(http.MethodPost, "/v1/turns?token=the-secret-token",
		`{"turns":[{"session_id":"the-secret-session","user_message":"the secret message"}]}`))

	require.Equal(t, 1, spy.calls)
	got := answered(t, s.logs.String())
	require.Len(t, got, 1)
	line := got[0]
	assert.Equal(t, "debug", line["level"], "a success is logged at debug")
	assert.Equal(t, "network", line["listener"])
	assert.Equal(t, "POST", line["method"])
	assert.Equal(t, "/v1/turns", line["route"])
	assert.InDelta(t, http.StatusOK, line["status"], 0)
	assert.Contains(t, line, "duration")
	assert.NotContains(t, s.logs.String(), "secret")
}

func TestARequestIsLoggedWithThePatternOfItsRoute(t *testing.T) {
	_, route := recall()
	s := newServer(t, []api.Route{route})

	serve(s.socket, local, request(http.MethodGet, "/v1/recalls/the-secret-session/3", ""))
	serve(s.socket, local, request(http.MethodGet, "/v1/the-secret-path", ""))

	got := answered(t, s.logs.String())
	require.Len(t, got, 2)
	assert.Equal(t, "/v1/recalls/{session_id}/{turn_index}", got[0]["route"])
	assert.Equal(t, "/", got[1]["route"], "a path no route serves")
	assert.Equal(t, "info", got[1]["level"], "a refusal is logged at info")
	assert.NotContains(t, s.logs.String(), "secret")
}

func TestAFailureIsLoggedAtWarn(t *testing.T) {
	s := failing(t, errors.New("the disk is full"))

	serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""))

	got := answered(t, s.logs.String())
	require.Len(t, got, 1)
	assert.Equal(t, "warn", got[0]["level"])
	assert.InDelta(t, http.StatusInternalServerError, got[0]["status"], 0)
}

func TestTheLogTakesTheStatusTheHandlerWrote(t *testing.T) {
	for name, c := range map[string]struct {
		handler http.HandlerFunc
		status  float64
	}{
		"nothing written": {func(http.ResponseWriter, *http.Request) {}, http.StatusOK},
		"a body alone":    {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }, http.StatusOK},
		"an early hint": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusAccepted)
		}, http.StatusAccepted},
		"a flush": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			assert.NoError(t, http.NewResponseController(w).Flush(), "the writer of the connection is reached")
		}, http.StatusCreated},
	} {
		logs := &syncBuffer{}
		h := api.Logged("socket", c.handler, zerolog.New(logs).Level(zerolog.DebugLevel))

		h.ServeHTTP(httptest.NewRecorder(), request(http.MethodGet, "/", ""))

		got := answered(t, logs.String())
		require.Len(t, got, 1, name)
		assert.InDelta(t, c.status, got[0]["status"], 0, name)
	}
}

func TestTheJoinIsLoggedOnTheNetwork(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)

	serve(s.join, joiner, request(http.MethodPost, "/v1/join", `{"code_id":"the-secret-code"}`))

	got := answered(t, s.logs.String())
	require.Len(t, got, 1)
	assert.Equal(t, "network", got[0]["listener"])
	assert.Equal(t, "/v1/join", got[0]["route"])
	assert.NotContains(t, s.logs.String(), "secret")
}
