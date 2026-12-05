package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// versionsHeader is the header the answers of the server name the versions of the API it serves in.
const versionsHeader = "Remember-Api-Versions"

// versioned is a server whose answers name the versions of the API in header, or none for a nil
// header, as those of an older server or of a proxy. It answers the versions answers returns, one
// per request of the version in turn, and the turns turns returns, an empty answer when nil; it
// counts every request, and those of each route.
type versioned struct {
	header   []string
	answers  func(n int32, w http.ResponseWriter, r *http.Request)
	turns    func(n int32, w http.ResponseWriter, r *http.Request)
	requests atomic.Int32
	versions atomic.Int32
	sent     atomic.Int32
}

func (v *versioned) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, r *http.Request) {
		v.answers(v.versions.Add(1), w, r)
	})
	mux.HandleFunc("POST /v1/turns", func(w http.ResponseWriter, r *http.Request) {
		n := v.sent.Add(1)
		if v.turns == nil {
			writeMessage(w, r, http.StatusOK, &rememberv1.SubmitTurnsResponse{})
			return
		}
		v.turns(n, w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.requests.Add(1)
		for _, value := range v.header {
			w.Header().Add(versionsHeader, value)
		}
		mux.ServeHTTP(w, r)
	})
}

// newVersioned serves v on the socket of a new home, and returns a client of it.
func newVersioned(t *testing.T, v *versioned) client.Client {
	t.Helper()
	home := newHome(t)
	serveSocket(t, home, v.handler())
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	return c
}

func serving(versions ...string) func(int32, http.ResponseWriter, *http.Request) {
	return func(_ int32, w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.GetVersionResponse{Version: "9.0.0", ApiVersions: versions})
	}
}

// notFound answers NOT_FOUND, as a server that does not serve the route of a request.
func notFound(_ int32, w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, "NOT_FOUND", "no route serves this path")
}

// submit sends one turn with c.
func submit(t *testing.T, ctx context.Context, c client.Client) error {
	t.Helper()
	_, err := c.SubmitTurns(ctx, &rememberv1.SubmitTurnsRequest{Turns: []*rememberv1.TurnTrace{{SessionId: "s1", TurnIndex: 1}}})
	return err
}

func TestTheFirstCallOfAClientIsItsOneRequest(t *testing.T) {
	for name, paired := range map[string]bool{"socket": false, "network": true} {
		t.Run(name, func(t *testing.T) {
			home := newHome(t)
			s := newAPI(t, home)
			if paired {
				s.network.pairHome(t, home)
			}
			c, err := client.New(home, machineKeys(home))
			require.NoError(t, err)
			s.answers(&rememberv1.SearchResponse{}, nil)

			_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
			require.NoError(t, err)
			assert.Equal(t, []string{"POST /v1/search"}, s.requests(), "the server named the versions of its API in its answer")

			_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
			require.NoError(t, err)
			assert.Equal(t, []string{"POST /v1/search", "POST /v1/search"}, s.requests())
		})
	}
}

func TestAServerThatNamesTheVersionOfTheClientIsCheckedOnce(t *testing.T) {
	v := &versioned{header: []string{"v1"}}
	c := newVersioned(t, v)

	for range 3 {
		require.NoError(t, submit(t, t.Context(), c))
	}

	assert.Equal(t, int32(3), v.requests.Load())
	assert.Zero(t, v.versions.Load())
}

func TestTheVersionsAnAnswerNamesAreReadFromEachOfItsValues(t *testing.T) {
	for name, header := range map[string][]string{
		"a list":          {"v0, v1 ,v2"},
		"a value each":    {"v0", "v1"},
		"spaces and gaps": {" , v1,"},
	} {
		v := &versioned{header: header, turns: notFound}
		c := newVersioned(t, v)

		err := submit(t, t.Context(), c)

		require.ErrorIs(t, err, client.ErrNotFound, name)
		require.NotErrorIs(t, err, client.ErrIncompatibleAPI, name)
		assert.Zero(t, v.versions.Load(), name)
	}
}

func TestAFailureOfAServerThatDoesNotNameTheVersionOfTheClientIsRefused(t *testing.T) {
	for name, refusal := range map[string]struct {
		header  []string
		message string
	}{
		"another version": {[]string{"v2", "v3"}, "INCOMPATIBLE_API: the server serves the api v2, v3, and this remember speaks v1: update the older one"},
		"no version":      {[]string{""}, "INCOMPATIBLE_API: the server serves the api none, and this remember speaks v1: update the older one"},
	} {
		v := &versioned{header: refusal.header, turns: notFound}
		c := newVersioned(t, v)

		err := submit(t, t.Context(), c)

		require.ErrorIs(t, err, client.ErrIncompatibleAPI, name)
		assert.Equal(t, refusal.message, err.Error(), name)
		assert.Equal(t, int32(1), v.requests.Load(), name)
	}
}

func TestAWriteAServerThatDoesNotNameTheVersionOfTheClientAcceptedIsKept(t *testing.T) {
	v := &versioned{header: []string{"v2"}, turns: func(n int32, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			writeMessage(w, r, http.StatusOK, &rememberv1.SubmitTurnsResponse{})
			return
		}
		notFound(n, w, r)
	}}
	c := newVersioned(t, v)

	first := submit(t, t.Context(), c)
	second := submit(t, t.Context(), c)

	require.NoError(t, first, "the server did what it was asked")
	require.ErrorIs(t, second, client.ErrIncompatibleAPI, "the server is not taken for one that serves the client")
	assert.Zero(t, v.versions.Load())
}

func TestAFailureThatNamesNoVersionsFallsBackOnTheVersionOnce(t *testing.T) {
	v := &versioned{answers: serving("v1", "v2"), turns: notFound}
	c := newVersioned(t, v)

	for range 3 {
		require.ErrorIs(t, submit(t, t.Context(), c), client.ErrNotFound)
	}

	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(3), v.sent.Load())
	assert.Equal(t, int32(4), v.requests.Load())
}

func TestAClientToldTheVersionWasCheckedDoesNotReadIt(t *testing.T) {
	v := &versioned{answers: serving("v1")}
	home := newHome(t)
	serveSocket(t, home, v.handler())
	c, err := client.New(home, machineKeys(home), client.WithVersionChecked())
	require.NoError(t, err)

	require.NoError(t, submit(t, t.Context(), c))

	assert.Zero(t, v.versions.Load())
	assert.Equal(t, int32(1), v.sent.Load())
}

func TestASuccessThatNamesNoVersionsReadsNoVersion(t *testing.T) {
	v := &versioned{answers: serving("v2")}
	c := newVersioned(t, v)

	for range 3 {
		require.NoError(t, submit(t, t.Context(), c), "the version could change nothing of a success")
	}

	assert.Zero(t, v.versions.Load())
	assert.Equal(t, int32(3), v.requests.Load())
}

func TestFailuresInParallelReadTheVersionOnce(t *testing.T) {
	v := &versioned{answers: serving("v1"), turns: notFound}
	c := newVersioned(t, v)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			assert.ErrorIs(t, submit(t, t.Context(), c), client.ErrNotFound)
		})
	}
	wg.Wait()

	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(8), v.sent.Load())
}

func TestAFailureOfAnOlderServerWithoutTheVersionOfTheClientIsRefused(t *testing.T) {
	v := &versioned{answers: serving("v2"), turns: notFound}
	c := newVersioned(t, v)

	err := submit(t, t.Context(), c)

	require.ErrorIs(t, err, client.ErrIncompatibleAPI)
	assert.Equal(t, "INCOMPATIBLE_API: the server, remember 9.0.0, serves the api v2, and this remember speaks v1: update the older one", err.Error())
	assert.Equal(t, int32(1), v.versions.Load())
}

func TestAVersionThatFailedIsReadAgainByTheNextFailure(t *testing.T) {
	v := &versioned{turns: notFound, answers: func(n int32, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "not yet")
			return
		}
		serving("v1")(n, w, r)
	}}
	c := newVersioned(t, v)

	first := submit(t, t.Context(), c)
	second := submit(t, t.Context(), c)
	third := submit(t, t.Context(), c)

	require.ErrorIs(t, first, client.ErrNotFound, "a version that cannot be read takes nothing from the answer")
	require.NotErrorIs(t, first, client.ErrInternal)
	require.ErrorIs(t, second, client.ErrNotFound)
	require.ErrorIs(t, third, client.ErrNotFound)
	assert.Equal(t, int32(2), v.versions.Load())
	assert.Equal(t, int32(3), v.sent.Load())
}

func TestAFailureOfAProxyIsTheFailureOfTheCall(t *testing.T) {
	gateway := func(_ int32, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}
	v := &versioned{answers: gateway, turns: gateway}
	c := newVersioned(t, v)

	err := submit(t, t.Context(), c)

	apiErr, ok := errors.AsType[*client.Error](err)
	require.True(t, ok, err)
	assert.Equal(t, "HTTP_502", apiErr.Code)
	assert.Equal(t, "POST /v1/turns: HTTP_502 (502)", err.Error())
	assert.Equal(t, int32(1), v.versions.Load())
}

func TestACallThatWaitsForAnotherToReadTheVersionEndsWithItsContext(t *testing.T) {
	reading, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	t.Cleanup(func() { released.Do(func() { close(release) }) })
	v := &versioned{turns: notFound, answers: func(n int32, w http.ResponseWriter, r *http.Request) {
		close(reading)
		<-release
		serving("v1")(n, w, r)
	}}
	c := newVersioned(t, v)
	// The context of the second call ends once its answer is read whole, while the first call holds
	// the version; its bound fails the test rather than hang it, should that signal never come.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{PutIdleConn: func(error) { cancel() }})
	done := make(chan error, 1)
	go func() { done <- submit(t, t.Context(), c) }()
	select {
	case <-reading:
	case <-ctx.Done():
		require.FailNow(t, "the first call never read the version")
	}

	err := submit(t, ctx, c)
	released.Do(func() { close(release) })

	require.ErrorIs(t, ctx.Err(), context.Canceled, "the answer read whole ended the call, not its bound")
	require.ErrorIs(t, err, client.ErrNotFound, "the call keeps its answer")
	select {
	case first := <-done:
		require.ErrorIs(t, first, client.ErrNotFound)
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the first call never ended")
	}
	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(2), v.sent.Load())
}

func TestTheVersionAloneIsReadOfAnIncompatibleServer(t *testing.T) {
	c := newVersioned(t, &versioned{answers: serving("v2")})

	got, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.NoError(t, err)
	assert.Equal(t, []string{"v2"}, got.GetApiVersions())
}

func TestTheAdministrationChecksTheVersionToo(t *testing.T) {
	home := newHome(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, r *http.Request) { serving("v2")(1, w, r) })
	serveSocket(t, home, mux)

	_, err := client.NewAdmin(home).ListPeople(t.Context(), &rememberv1.ListPeopleRequest{})

	require.ErrorIs(t, err, client.ErrIncompatibleAPI)
}
