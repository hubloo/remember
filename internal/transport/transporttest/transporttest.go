// Package transporttest is the contract every Transport passes.
package transporttest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/transport"
)

// Subject is a transport, the way a caller it lets in reaches its listeners, who it proves that
// caller is, and the way a stranger reaches them.
type Subject struct {
	Transport transport.Transport
	// Client returns a client that reaches ln, a listener of Transport, as a caller the transport
	// lets in, and the URL of its root.
	Client func(t *testing.T, ln net.Listener) (*http.Client, string)
	// Identity is who the transport proves the requests of Client come from.
	Identity transport.Identity
	// Stranger returns a client that reaches ln, a listener of Transport, as a caller the
	// transport must refuse, and the URL of its root. It is called before ln serves anything.
	Stranger func(t *testing.T, ln net.Listener) (*http.Client, string)
}

// Run runs the contract against the subjects open returns, each one new.
func Run(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	t.Run("serves HTTP on the listener it opens", func(t *testing.T) {
		s := open(t)
		ln := listen(t, s.Transport)
		serve(t, ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "pong")
		}))
		client, root := s.Client(t, ln)

		status, body := get(t, client, root+"/v1/version")

		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, "pong", body)
	})

	t.Run("identifies the caller it lets in", func(t *testing.T) {
		s := open(t)
		ln := listen(t, s.Transport)
		identities := make(chan transport.Identity, 1)
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := transport.IdentityFrom(r.Context())
			if err != nil {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			identities <- id
			w.WriteHeader(http.StatusNoContent)
		})
		serve(t, ln, transport.Handler(transport.Listener{Transport: s.Transport, Handler: handler}, zerolog.Nop()))
		client, root := s.Client(t, ln)

		status, _ := get(t, client, root+"/")

		require.Equal(t, http.StatusNoContent, status, "the request reaches its handler identified")
		id := <-identities
		assert.Equal(t, s.Identity, id)
		assert.NotEqual(t, transport.KindNone, id.Kind)
	})

	t.Run("refuses a stranger before any handler", func(t *testing.T) {
		s := open(t)
		ln := listen(t, s.Transport)
		client, root := s.Stranger(t, ln)
		client.Timeout = 10 * time.Second
		reached := make(chan struct{}, 1)
		handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		})
		serve(t, ln, transport.Handler(transport.Listener{Transport: s.Transport, Handler: handler, Join: handler}, zerolog.Nop()))

		status, _, err := do(t.Context(), client, root+"/")

		if err == nil {
			assert.Equal(t, http.StatusUnauthorized, status, "a stranger let through the connection is refused at its request")
		}
		assert.Empty(t, reached, "no handler served the stranger")
	})

	t.Run("names where it listens", func(t *testing.T) {
		assert.NotEmpty(t, open(t).Transport.Address())
	})

	t.Run("serves requests at once", func(t *testing.T) {
		s := open(t)
		ln := listen(t, s.Transport)
		serve(t, ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		client, root := s.Client(t, ln)
		const requests = 8
		statuses := make([]int, requests)
		errs := make([]error, requests)
		var wg sync.WaitGroup
		for i := range requests {
			wg.Go(func() { statuses[i], _, errs[i] = do(t.Context(), client, root+"/") })
		}
		wg.Wait()

		require.NoError(t, errors.Join(errs...))
		for _, status := range statuses {
			assert.Equal(t, http.StatusNoContent, status)
		}
	})

	t.Run("stops accepting once its listener is closed", func(t *testing.T) {
		s := open(t)
		ln := listen(t, s.Transport)
		client, root := s.Client(t, ln)
		require.NoError(t, ln.Close())
		client.Timeout = 5 * time.Second

		_, _, err := do(t.Context(), client, root+"/")

		require.Error(t, err)
	})

	t.Run("listens again once its listener is closed", func(t *testing.T) {
		s := open(t)
		first := listen(t, s.Transport)
		require.NoError(t, first.Close())

		second := listen(t, s.Transport)
		serve(t, second, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		client, root := s.Client(t, second)
		status, _ := get(t, client, root+"/")

		assert.Equal(t, http.StatusNoContent, status)
	})
}

func listen(t *testing.T, tr transport.Transport) net.Listener {
	t.Helper()
	ln, err := tr.Listen(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// serve serves handler on ln until the end of the test.
func serve(t *testing.T, ln net.Listener, handler http.Handler) {
	t.Helper()
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			t.Errorf("serve: %v", err)
		}
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
}

func get(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	status, body, err := do(t.Context(), client, url)
	require.NoError(t, err)
	return status, body
}

// do sends a GET to url and reads the answer, for a goroutine of a test, where require cannot stop
// it.
func do(ctx context.Context, client *http.Client, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", fmt.Errorf("make a request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("send a request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", fmt.Errorf("read an answer: %w", err)
	}
	return resp.StatusCode, string(body), nil
}
