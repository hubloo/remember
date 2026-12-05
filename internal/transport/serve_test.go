package transport_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
)

// noShutdown is the shutdowner of a test that never expects a shutdown.
type noShutdown struct{}

func (noShutdown) Shutdown(...fx.ShutdownOption) error { return errors.New("unexpected shutdown") }

var local = transport.Identity{Kind: transport.KindLocal, Machine: ownMachine}

// loopback returns a transport listening on the loopback that identifies every request with
// identify, and the address it listens on once it does.
func loopback(t *testing.T, identify func(*http.Request) (transport.Identity, error)) (*mocks.Transport, func() string) {
	t.Helper()
	tr := mocks.NewTransport(t)
	addresses := make(chan string, 1)
	tr.EXPECT().Listen(mock.Anything).RunAndReturn(func(ctx context.Context) (net.Listener, error) {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
		if err == nil {
			addresses <- ln.Addr().String()
		}
		return ln, err //nolint:wrapcheck // the test reads it as it is
	}).Maybe()
	tr.EXPECT().Address().Return("tcp:loopback").Maybe()
	tr.EXPECT().Identify(mock.Anything).RunAndReturn(identify).Maybe()
	var address string
	return tr, func() string {
		if address == "" {
			address = <-addresses
		}
		return address
	}
}

func identifyAs(id transport.Identity) func(*http.Request) (transport.Identity, error) {
	return func(*http.Request) (transport.Identity, error) { return id, nil }
}

func get(t *testing.T, address string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/", nil)
	require.NoError(t, err)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

// tellsTheKind answers the kind of the identity in the context of the request.
var tellsTheKind = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	id, err := transport.IdentityFrom(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusTeapot)
		return
	}
	_, _ = fmt.Fprintf(w, "kind %d", id.Kind)
})

func TestServeAnswersWithTheIdentityOfTheRequest(t *testing.T) {
	tr, address := loopback(t, identifyAs(local))
	lc := fxtest.NewLifecycle(t)
	var logs syncBuffer

	transport.Serve(lc, noShutdown{}, transport.Listener{Name: "socket", Transport: tr, Handler: tellsTheKind}, zerolog.New(&logs))
	lc.RequireStart()

	status, body := get(t, address())
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, fmt.Sprintf("kind %d", transport.KindLocal), body, "the handler reads the identity the transport proved")
	assert.Contains(t, logs.String(), `"listener":"socket"`)
	assert.Contains(t, logs.String(), `"message":"listening"`)
	lc.RequireStop()
}

func TestServeFailsToStartWhenTheTransportCannotListen(t *testing.T) {
	tr := mocks.NewTransport(t)
	tr.EXPECT().Listen(mock.Anything).Return(nil, errors.New("taken"))
	tr.EXPECT().Address().Return("tcp:taken")
	lc := fxtest.NewLifecycle(t)

	transport.Serve(lc, noShutdown{}, transport.Listener{Transport: tr, Handler: tellsTheKind}, zerolog.Nop())

	require.ErrorContains(t, lc.Start(t.Context()), "listen on tcp:taken: taken")
}

// serveOne serves one request through the handler of a listener whose transport identifies it with
// identify, and returns the answer and the logs.
func serveOne(t *testing.T, l transport.Listener, identify func(*http.Request) (transport.Identity, error)) (*httptest.ResponseRecorder, string) {
	t.Helper()
	tr := mocks.NewTransport(t)
	tr.EXPECT().Identify(mock.Anything).RunAndReturn(identify)
	l.Transport = tr
	var logs bytes.Buffer
	w := httptest.NewRecorder()

	transport.Handler(l, zerolog.New(&logs)).ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	return w, logs.String()
}

// unreached fails the test when a refused request reaches it.
func unreached(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a refused request reached the handler") })
}

func TestHandlerRefusesARequestOfNoOneItKnows(t *testing.T) {
	for name, identify := range map[string]func(*http.Request) (transport.Identity, error){
		"unauthenticated": func(*http.Request) (transport.Identity, error) {
			return transport.Identity{}, fmt.Errorf("an unknown key: %w", transport.ErrUnauthenticated)
		},
		"an identity that says too little": identifyAs(transport.Identity{Kind: transport.KindMachine, Key: []byte{1}}),
		"no identity":                      identifyAs(transport.Identity{}),
		"joining where no join is served":  identifyAs(transport.Identity{Kind: transport.KindJoining, Key: []byte{1}}),
	} {
		w, logs := serveOne(t, transport.Listener{Name: "network", Handler: unreached(t)}, identify)

		assert.Equal(t, http.StatusUnauthorized, w.Code, name)
		assert.Empty(t, w.Body.String(), "%s: nothing of the reason", name)
		assert.Equal(t, "close", w.Header().Get("Connection"), name)
		assert.Contains(t, logs, `"level":"debug","listener":"network"`, name)
		assert.Contains(t, logs, `"message":"refuse a request"`, name)
	}
}

func TestHandlerAnswersUnavailableWhenTheTransportCannotTell(t *testing.T) {
	w, logs := serveOne(t, transport.Listener{Name: "network", Handler: unreached(t)}, func(*http.Request) (transport.Identity, error) {
		return transport.Identity{}, errors.New("the machines cannot be read")
	})

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Equal(t, "close", w.Header().Get("Connection"))
	assert.Contains(t, logs, `"level":"warn","listener":"network","error":"the machines cannot be read"`)
}

func TestHandlerGivesTheListenerTheReasonOfARefusalAlone(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		reason error
	}{
		"unknown":        {fmt.Errorf("the key mch_2 of 10.0.0.7: %w", transport.ErrUnauthenticated), transport.ErrUnauthenticated},
		"cannot be told": {errors.New("the database at /srv/remember.db cannot be read"), transport.ErrUnavailable},
	} {
		var refused error
		l := transport.Listener{Handler: unreached(t), Refuse: func(w http.ResponseWriter, _ *http.Request, reason error) {
			refused = reason
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"code":"`+reason.Error()+`"}`)
		}}

		w, _ := serveOne(t, l, func(*http.Request) (transport.Identity, error) { return transport.Identity{}, c.err })

		assert.Same(t, c.reason, refused, "%s: the sentinel itself, nothing of the error", name)
		assert.Equal(t, http.StatusForbidden, w.Code, name)
		assert.JSONEq(t, `{"code":"`+c.reason.Error()+`"}`, w.Body.String(), name)
		assert.Equal(t, "close", w.Header().Get("Connection"), "%s: the connection of a refusal closes whoever answers it", name)
	}
}

func TestHandlerSendsAJoiningMachineToTheJoinAlone(t *testing.T) {
	key := []byte{1, 2, 3}
	keys := make(chan []byte, 1)
	join := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := transport.JoiningKeyFrom(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		keys <- got
		w.WriteHeader(http.StatusNoContent)
	})

	w, _ := serveOne(t, transport.Listener{Handler: unreached(t), Join: join},
		identifyAs(transport.Identity{Kind: transport.KindJoining, Key: key}))

	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, key, <-keys, "the join reads the key the machine proved")
}

func TestHandlerNeverSendsAnotherRequestToTheJoin(t *testing.T) {
	for name, id := range map[string]transport.Identity{
		"local":   local,
		"machine": {Kind: transport.KindMachine, Machine: laptop, Key: []byte{1}},
	} {
		w, _ := serveOne(t, transport.Listener{Handler: tellsTheKind, Join: unreached(t)}, identifyAs(id))

		assert.Equal(t, http.StatusOK, w.Code, name)
		assert.Equal(t, fmt.Sprintf("kind %d", id.Kind), w.Body.String(), name)
	}
}

func TestHandlerTellsTheSightingsTheMachineOfEachRequestItServes(t *testing.T) {
	for name, id := range map[string]transport.Identity{
		"local":   local,
		"machine": {Kind: transport.KindMachine, Machine: laptop, Key: []byte{1}},
	} {
		sightings := mocks.NewSightings(t)
		sightings.EXPECT().Seen(id.Machine).Once()

		w, _ := serveOne(t, transport.Listener{Handler: tellsTheKind, Sightings: sightings}, identifyAs(id))

		assert.Equal(t, http.StatusOK, w.Code, name)
	}
}

func TestHandlerTellsTheSightingsNothingOfARequestItServesNoHandler(t *testing.T) {
	join := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for name, identify := range map[string]func(*http.Request) (transport.Identity, error){
		"joining": identifyAs(transport.Identity{Kind: transport.KindJoining, Key: []byte{1}}),
		"refused": func(*http.Request) (transport.Identity, error) {
			return transport.Identity{}, fmt.Errorf("an unknown key: %w", transport.ErrUnauthenticated)
		},
		"unavailable": func(*http.Request) (transport.Identity, error) {
			return transport.Identity{}, errors.New("the machines cannot be read")
		},
	} {
		// The mock fails the test on any call.
		w, _ := serveOne(t, transport.Listener{Handler: unreached(t), Join: join, Sightings: mocks.NewSightings(t)}, identify)

		assert.NotEqual(t, http.StatusOK, w.Code, name)
	}
}

func TestHandlerWithoutSightingsServesAsWell(t *testing.T) {
	w, _ := serveOne(t, transport.Listener{Handler: tellsTheKind}, identifyAs(local))

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestServeLogsWhatTheServerReports(t *testing.T) {
	broken := mocks.NewTransport(t)
	broken.EXPECT().Listen(mock.Anything).Return(&handshakeFailures{}, nil)
	broken.EXPECT().Address().Return("tcp:broken")
	broken.EXPECT().Identify(mock.Anything).Return(local, nil).Maybe()
	lc := fxtest.NewLifecycle(t)
	var logs syncBuffer
	panics := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })

	transport.Serve(lc, noShutdown{}, transport.Listener{Name: "network", Transport: broken, Handler: panics},
		zerolog.New(&logs).Level(zerolog.DebugLevel))
	lc.RequireStart()
	defer lc.RequireStop()

	require.Eventually(t, func() bool {
		text := logs.String()
		return strings.Contains(text, `"level":"debug","listener":"network","report":"http: TLS handshake error`) &&
			strings.Contains(text, `"level":"error","listener":"network","report":"http: panic serving`)
	}, 5*time.Second, 10*time.Millisecond, logs.String())
}

// handshakeFailures hands out a connection whose TLS handshake fails, then one that asks for a
// route, then nothing more.
type handshakeFailures struct {
	mu     sync.Mutex
	served int
	closed chan struct{}
}

func (l *handshakeFailures) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.closed == nil {
		l.closed = make(chan struct{})
	}
	l.served++
	served, closed := l.served, l.closed
	l.mu.Unlock()
	switch served {
	case 1:
		server, client := net.Pipe()
		go func() { _, _ = client.Write([]byte("not a hello")); _ = client.Close() }()
		return tls.Server(server, &tls.Config{MinVersion: tls.VersionTLS13}), nil
	case 2:
		server, client := net.Pipe()
		go func() {
			_, _ = client.Write([]byte("GET / HTTP/1.1\r\nHost: h\r\n\r\n"))
			_, _ = io.Copy(io.Discard, client)
		}()
		return server, nil
	default:
		<-closed
		return nil, net.ErrClosed
	}
}

func (l *handshakeFailures) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed == nil {
		l.closed = make(chan struct{})
	}
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return nil
}

func (l *handshakeFailures) Addr() net.Addr { return &net.TCPAddr{} }

// syncBuffer holds the logs the server writes while the test reads them.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// dialServed serves a listener of handler on the loopback, its transport identifying every request
// with identify, and returns a raw connection to it.
func dialServed(t *testing.T, handler http.Handler, identify func(*http.Request) (transport.Identity, error)) net.Conn {
	t.Helper()
	tr, address := loopback(t, identify)
	lc := fxtest.NewLifecycle(t)
	transport.Serve(lc, noShutdown{}, transport.Listener{Name: "network", Transport: tr, Handler: handler}, zerolog.Nop())
	lc.RequireStart()
	t.Cleanup(lc.RequireStop)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestServeIdentifiesOptionsStarAsAnyRequest(t *testing.T) {
	conn := dialServed(t, unreached(t), func(*http.Request) (transport.Identity, error) {
		return transport.Identity{}, transport.ErrUnauthenticated
	})

	_, err := io.WriteString(conn, "OPTIONS * HTTP/1.1\r\nHost: h\r\n\r\n")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	_ = resp.Body.Close()

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "refused as any request, not answered by net/http")
}

func TestServeClosesTheConnectionOfARefusal(t *testing.T) {
	conn := dialServed(t, unreached(t), func(*http.Request) (transport.Identity, error) {
		return transport.Identity{}, transport.ErrUnauthenticated
	})
	_, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: h\r\n\r\n")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	_, err = reader.ReadByte()

	require.ErrorIs(t, err, io.EOF)
}

func TestServeClosesAConnectionLeftIdle(t *testing.T) {
	t.Cleanup(transport.SetIdleTimeout(50 * time.Millisecond))
	conn := dialServed(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), identifyAs(local))
	_, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: h\r\n\r\n")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode)

	_, err = reader.ReadByte()

	require.ErrorIs(t, err, io.EOF, "the server closed the connection kept alive once idle")
}

func TestHandlerEndsTheContextOfARequestOnceItsTimeIsUp(t *testing.T) {
	t.Cleanup(transport.SetWriteTimeout(50 * time.Millisecond))
	var identified, routed error
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			routed = r.Context().Err()
		case <-time.After(5 * time.Second):
		}
	})

	serveOne(t, transport.Listener{Handler: handler}, func(r *http.Request) (transport.Identity, error) {
		select {
		case <-r.Context().Done():
			identified = r.Context().Err()
		case <-time.After(5 * time.Second):
		}
		return local, nil
	})

	require.ErrorIs(t, identified, context.DeadlineExceeded, "the transport identifies the request within its time")
	require.ErrorIs(t, routed, context.DeadlineExceeded, "the route is told its time is up")
}

func TestServeClosesTheConnectionOfABodyThatStalls(t *testing.T) {
	t.Cleanup(transport.SetReadTimeout(100 * time.Millisecond))
	reads := make(chan error, 1)
	conn := dialServed(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		reads <- err
	}), identifyAs(local))

	// Ten bytes announced, two sent, then nothing.
	_, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: h\r\nContent-Length: 10\r\n\r\nab")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = io.Copy(io.Discard, conn)

	require.NoError(t, err, "the server closed the connection before the deadline of the test")
	select {
	case err := <-reads:
		require.Error(t, err, "the handler never got the body")
	case <-time.After(5 * time.Second):
		t.Fatal("the handler never returned")
	}
}

func TestStopCutsTheRequestsThatOutliveItsOwnBound(t *testing.T) {
	t.Cleanup(transport.SetShutdownTimeout(50 * time.Millisecond))
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	tr, address := loopback(t, identifyAs(local))
	lc := fxtest.NewLifecycle(t)
	var logs syncBuffer
	transport.Serve(lc, noShutdown{}, transport.Listener{Name: "socket", Transport: tr, Handler: http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-release
		},
	)}, zerolog.New(&logs))
	lc.RequireStart()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: h\r\n\r\n")
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the request never reached its handler")
	}
	began := time.Now()

	require.NoError(t, lc.Stop(t.Context()), "a stop without a deadline of its own")

	assert.Less(t, time.Since(began), 5*time.Second, "the listener does not take the whole stop of the server")
	assert.Contains(t, logs.String(), `"message":"close the connections the stop left"`)
}

func TestStopClosesTheConnectionsOfRequestsThatOutliveIt(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	tr, address := loopback(t, identifyAs(local))
	lc := fxtest.NewLifecycle(t)
	var logs syncBuffer
	transport.Serve(lc, noShutdown{}, transport.Listener{Name: "socket", Transport: tr, Handler: http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) {
			close(entered)
			<-release
		},
	)}, zerolog.New(&logs))
	lc.RequireStart()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: h\r\n\r\n")
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the request never reached its handler")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	require.NoError(t, lc.Stop(ctx), "the server is stopped, its last request cut")

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = io.Copy(io.Discard, conn)
	require.NoError(t, err, "the connection of the request was closed")
	assert.Contains(t, logs.String(), `"message":"close the connections the stop left"`)
}
