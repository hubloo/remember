package client_test

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
	keystoremocks "github.com/hubloo/remember/internal/keystore/mocks"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// counting serves the version, and counts the requests that reached it.
func counting(reached *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		version(w, r)
	})
}

func TestNewReachesTheServerOfTheMachineWithoutAPairing(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, counting(&reached))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	got, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.NoError(t, err)
	assert.Equal(t, "1.2.3", got.GetVersion())
	assert.Equal(t, int32(1), reached.Load())
	assert.NoDirExists(t, home.ClientDir(), "no key made for the socket")
}

func TestNewReachesThePairedServerOverMutualTLS(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	n := newNetwork(t, counting(&reached))
	n.pairHome(t, home)
	serveSocket(t, home, http.NotFoundHandler())
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	got, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.NoError(t, err)
	assert.Equal(t, []string{"v1"}, got.GetApiVersions())
	assert.Equal(t, int32(1), reached.Load())
}

func TestNewReachesThePairedServerFromAHomeWhoseSocketDoesNotFit(t *testing.T) {
	home := longHome(t)
	var reached atomic.Int32
	n := newNetwork(t, counting(&reached))
	n.pairHome(t, home)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	got, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.NoError(t, err, "a client paired over the network never opens the socket")
	assert.Equal(t, "1.2.3", got.GetVersion())
	assert.Equal(t, int32(1), reached.Load())
}

func TestTheServerOfTheMachineRefusesAHomeWhoseSocketDoesNotFit(t *testing.T) {
	home := longHome(t)

	_, err := client.New(home, machineKeys(home))
	_, adminErr := client.NewAdmin(home)

	require.ErrorIs(t, err, config.ErrInvalidHome)
	require.ErrorIs(t, adminErr, config.ErrInvalidHome)
	assert.NoDirExists(t, home.Dir, "nothing is made")
}

func TestNewRefusesAPairingItCannotRead(t *testing.T) {
	home := newHome(t)
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("{"), 0o600))

	_, err := client.New(home, machineKeys(home))

	require.ErrorIs(t, err, client.ErrInvalidPairing)
}

func TestAPairedClientTalksToNoServerWithoutThePinnedKey(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	n := newNetwork(t, counting(&reached))
	n.pair(t, machineKeys(home))
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: n.url, Mode: config.NetworkMTLS, ServerKey: sha256.Sum256([]byte("another key")),
		Machine: client.Machine{ID: 2}, Person: client.Person{ID: 1},
	}))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, transport.ErrUnpinnedServer)
	require.NotErrorIs(t, err, client.ErrUnreachable, "the server was reached, and is not the right one")
	assert.Zero(t, reached.Load())
}

func TestAMachineTheServerDoesNotKnowIsUnauthenticated(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	n := newNetwork(t, counting(&reached))
	n.pairHome(t, home)
	n.paired.Store(nil)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, client.ErrUnauthenticated)
	require.NotErrorIs(t, err, client.ErrUnreachable)
	assert.Zero(t, reached.Load())
}

func TestAServerThatDoesNotListenIsUnreachable(t *testing.T) {
	home := newHome(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := ln.Addr().String()
	require.NoError(t, ln.Close())
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: "https://" + address, Mode: config.NetworkMTLS, ServerKey: sha256.Sum256([]byte("key")),
		Machine: client.Machine{ID: 2}, Person: client.Person{ID: 1},
	}))

	for name, c := range map[string]func() (client.Client, error){
		"paired":     func() (client.Client, error) { return client.New(home, machineKeys(home)) },
		"no pairing": func() (client.Client, error) { return client.New(newHome(t), machineKeys(home)) },
	} {
		c, err := c()
		require.NoError(t, err, name)

		_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

		require.ErrorIs(t, err, client.ErrUnreachable, name)
	}
}

func TestAHandshakeThatNeverEndsIsUnreachableAndLetGo(t *testing.T) {
	home := newHome(t)
	client.SetDialTimeout(t, 100*time.Millisecond)
	// A listener that accepts and never answers, and tells when the machine closes the connection.
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	closed := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, conn)
		close(closed)
	}()
	pairWith(t, home, "https://"+ln.Addr().String(), sha256.Sum256([]byte("key")))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	// The call has no deadline of its own: the dial ends within its bound.
	_, err = c.GetRecap(t.Context(), &rememberv1.GetRecapRequest{})

	require.ErrorIs(t, err, client.ErrUnreachable)
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		require.Fail(t, "the machine keeps the connection open")
	}
}

func TestAKeyTheMachineCannotReadIsNeitherUnreachableNorTheServers(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	n := newNetwork(t, counting(&reached))
	n.pairHome(t, home)
	keys := keystoremocks.NewKeyStore(t)
	keys.EXPECT().Certificate(mock.Anything).Return(tls.Certificate{}, keystore.ErrKeyExposed)
	c, err := client.New(home, keys)
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, keystore.ErrKeyExposed)
	require.NotErrorIs(t, err, client.ErrUnreachable)
	assert.Zero(t, reached.Load())
}

func TestACallCancelledOnceItReachedTheServerIsNotUnreachable(t *testing.T) {
	home := newHome(t)
	received := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", version)
	mux.HandleFunc("POST /v1/turns", func(_ http.ResponseWriter, r *http.Request) {
		close(received)
		<-r.Context().Done()
	})
	serveSocket(t, home, mux)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		select {
		case <-received:
		case <-ctx.Done():
		}
		cancel()
	}()

	_, err = c.SubmitTurns(ctx, &rememberv1.SubmitTurnsRequest{})

	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, client.ErrUnreachable, "the turns may have been taken")
}

func TestACallWhoseContextEndedReachesNothing(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, counting(&reached))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = c.Search(ctx, &rememberv1.SearchRequest{})

	require.ErrorIs(t, err, client.ErrUnreachable)
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, reached.Load())
}

func TestAnErrorNeverQuotesWhereItWent(t *testing.T) {
	home := newHome(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/version", version)
	// A server that hangs up without an answer.
	mux.HandleFunc("GET /v1/recalls/{session}/{turn}", func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	serveSocket(t, home, mux)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetRecall(t.Context(), &rememberv1.GetRecallRequest{SessionId: "session-of-the-agent", TurnIndex: 3})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "GET /v1/recalls/{session_id}/{turn_index}: ")
	assert.NotContains(t, err.Error(), "session-of-the-agent")
	var urlErr *url.Error
	require.NotErrorAs(t, err, &urlErr)
}

func TestAHandshakeTheServerFailsIsUnreachable(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	// A server of TLS 1.2 alone, which no machine speaks.
	srv := httptest.NewUnstartedServer(counting(&reached))
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: srv.URL, Mode: config.NetworkMTLS, ServerKey: sha256.Sum256([]byte("key")),
		Machine: client.Machine{ID: 2}, Person: client.Person{ID: 1},
	}))
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, client.ErrUnreachable)
	require.ErrorContains(t, err, "tls handshake: ")
	assert.Zero(t, reached.Load())
}

// pairWith pairs the machine of home with the server at server, whose key has the fingerprint pin.
func pairWith(t *testing.T, home config.Home, server string, pin transport.Fingerprint) {
	t.Helper()
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: server, Mode: config.NetworkMTLS, ServerKey: pin, Machine: client.Machine{ID: 2}, Person: client.Person{ID: 1},
	}))
}

// impostor serves TLS 1.3 with the certificate of a server, signed with another key, as one who
// copied the certificate and not its key. It returns its address, the fingerprint of the key of the
// certificate, and the names the machines ask it for.
func impostor(t *testing.T) (string, transport.Fingerprint, <-chan string) {
	t.Helper()
	server, err := file.New(filepath.Join(t.TempDir(), "server")).Certificate(t.Context())
	require.NoError(t, err)
	other, err := file.New(filepath.Join(t.TempDir(), "other")).Certificate(t.Context())
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(server.Certificate[0])
	require.NoError(t, err)
	names := make(chan string, 16)
	inner, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ln := tls.NewListener(inner, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: server.Certificate, PrivateKey: other.PrivateKey}},
		ClientAuth:   tls.RequestClientCert,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			select {
			case names <- hello.ServerName:
			default:
			}
			return nil, nil //nolint:nilnil // the configuration of the listener
		},
	})
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = conn.(*tls.Conn).HandshakeContext(t.Context()) //nolint:forcetypeassert // a listener of TLS
			}()
		}
	}()
	return ln.Addr().String(), transport.FingerprintOf(leaf.RawSubjectPublicKeyInfo), names
}

func TestAServerThatShowsThePinnedCertificateWithoutItsKeyIsNotTheServer(t *testing.T) {
	home := newHome(t)
	address, pin, _ := impostor(t)
	pairWith(t, home, "https://"+address, pin)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, transport.ErrUnpinnedServer)
	require.NotErrorIs(t, err, client.ErrUnreachable, "the server was reached, and is not the right one")
}

func TestAPairedClientNamesTheHostOfItsServer(t *testing.T) {
	home := newHome(t)
	address, pin, names := impostor(t)
	_, port, err := net.SplitHostPort(address)
	require.NoError(t, err)
	pairWith(t, home, "https://localhost:"+port, pin)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, transport.ErrUnpinnedServer)
	select {
	case name := <-names:
		assert.Equal(t, "localhost", name)
	default:
		require.Fail(t, "the server was asked for no name")
	}
}

func TestASocketServedByAnotherUserIsSentNothing(t *testing.T) {
	home := newHome(t)
	var reached atomic.Int32
	serveSocket(t, home, counting(&reached))
	client.SetUserID(t, os.Getuid()+1)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})
	_, adminErr := newAdmin(t, home).GetVersion(t.Context(), &rememberv1.GetVersionRequest{})

	require.ErrorIs(t, err, client.ErrForeignServer)
	require.NotErrorIs(t, err, client.ErrUnreachable)
	require.ErrorIs(t, adminErr, client.ErrForeignServer)
	assert.Zero(t, reached.Load())
}
