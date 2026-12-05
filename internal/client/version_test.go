package client_test

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// versioned serves the versions answers returns, one per request of the version in turn, and an
// empty search; it counts the requests of each.
type versioned struct {
	answers  func(n int32, w http.ResponseWriter, r *http.Request)
	versions atomic.Int32
	searches atomic.Int32
}

func (v *versioned) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, r *http.Request) {
		v.answers(v.versions.Add(1), w, r)
	})
	mux.HandleFunc("POST /v1/search", func(w http.ResponseWriter, r *http.Request) {
		v.searches.Add(1)
		writeMessage(w, r, http.StatusOK, &rememberv1.SearchResponse{})
	})
	return mux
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

func TestTheVersionIsReadOnceBeforeTheFirstCall(t *testing.T) {
	v := &versioned{answers: serving("v1", "v2")}
	c := newVersioned(t, v)

	for range 3 {
		_, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
		require.NoError(t, err)
	}

	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(3), v.searches.Load())
}

func TestAClientToldTheVersionWasCheckedDoesNotReadIt(t *testing.T) {
	v := &versioned{answers: serving("v1")}
	home := newHome(t)
	serveSocket(t, home, v.handler())
	c, err := client.New(home, machineKeys(home), client.WithVersionChecked())
	require.NoError(t, err)

	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

	require.NoError(t, err)
	assert.Zero(t, v.versions.Load())
	assert.Equal(t, int32(1), v.searches.Load())
}

func TestCallsInParallelReadTheVersionOnce(t *testing.T) {
	v := &versioned{answers: serving("v1")}
	c := newVersioned(t, v)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
			assert.NoError(t, err)
		})
	}
	wg.Wait()

	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(8), v.searches.Load())
}

func TestAServerWithoutTheVersionOfTheClientIsRefused(t *testing.T) {
	v := &versioned{answers: serving("v2")}
	c := newVersioned(t, v)

	_, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

	require.ErrorIs(t, err, client.ErrIncompatibleAPI)
	assert.Equal(t, "INCOMPATIBLE_API: the server, remember 9.0.0, serves the api v2, and this remember speaks v1: update the older one", err.Error())
	assert.Zero(t, v.searches.Load())
}

func TestTheVersionAloneIsReadOfAnIncompatibleServer(t *testing.T) {
	c := newVersioned(t, &versioned{answers: serving("v2")})

	got, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.NoError(t, err)
	assert.Equal(t, []string{"v2"}, got.GetApiVersions())
}

func TestAVersionThatFailedIsReadAgainByTheNextCall(t *testing.T) {
	v := &versioned{answers: func(n int32, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "not yet")
			return
		}
		serving("v1")(n, w, r)
	}}
	c := newVersioned(t, v)

	_, first := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
	_, second := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

	require.ErrorIs(t, first, client.ErrInternal)
	require.ErrorContains(t, first, "GET /v1/version: ")
	require.NoError(t, second)
	assert.Equal(t, int32(2), v.versions.Load())
	assert.Equal(t, int32(1), v.searches.Load())
}

func TestACallThatEndsWhileAnotherReadsTheVersionReachesNothing(t *testing.T) {
	reading, release := make(chan struct{}), make(chan struct{})
	v := &versioned{answers: func(n int32, w http.ResponseWriter, r *http.Request) {
		close(reading)
		<-release
		serving("v1")(n, w, r)
	}}
	c := newVersioned(t, v)
	done := make(chan error, 1)
	go func() {
		_, err := c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
		done <- err
	}()
	<-reading
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := c.Search(ctx, &rememberv1.SearchRequest{Query: "queue"})
	close(release)

	require.ErrorIs(t, err, client.ErrUnreachable)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, <-done)
	assert.Equal(t, int32(1), v.versions.Load())
	assert.Equal(t, int32(1), v.searches.Load())
}

func TestTheAdministrationReadsTheVersionToo(t *testing.T) {
	home := newHome(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", func(w http.ResponseWriter, r *http.Request) { serving("v2")(1, w, r) })
	serveSocket(t, home, mux)

	_, err := client.NewAdmin(home).ListPeople(t.Context(), &rememberv1.ListPeopleRequest{})

	require.ErrorIs(t, err, client.ErrIncompatibleAPI)
}
