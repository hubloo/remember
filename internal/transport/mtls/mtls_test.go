package mtls_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
	keystoremocks "github.com/hubloo/remember/internal/keystore/mocks"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/mtls"
	"github.com/hubloo/remember/internal/transport/transporttest"
)

// server is an mtls network and what it reads: the key store of the server, the machines paired
// with it and whether a pairing code is pending.
type server struct {
	network transport.Network
	keys    keystore.KeyStore
	paired  machineSet
	// broken makes ByKey fail, pendingBroken PairingPending, as a database that cannot be read.
	broken        atomic.Bool
	pendingBroken atomic.Bool
	pending       atomic.Bool
	logs          *syncBuffer
}

// syncBuffer holds the logs the handshakes write while the test reads them.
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

// machineSet is the machines the handshakes find, by the fingerprint of their key, while a test
// changes them.
type machineSet struct {
	mu       sync.Mutex
	machines map[transport.Fingerprint]transport.Machine
}

func (s *machineSet) pair(key []byte, machine transport.Machine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machines == nil {
		s.machines = map[transport.Fingerprint]transport.Machine{}
	}
	s.machines[transport.FingerprintOf(key)] = machine
}

func (s *machineSet) remove(key []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.machines, transport.FingerprintOf(key))
}

func (s *machineSet) find(key []byte) (transport.Machine, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	machine, ok := s.machines[transport.FingerprintOf(key)]
	return machine, ok
}

var laptop = transport.Machine{ID: 2, PersonID: 1}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{keys: file.New(filepath.Join(t.TempDir(), "tls")), logs: &syncBuffer{}}
	machines := mocks.NewMachines(t)
	machines.EXPECT().ByKey(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key []byte) (transport.Machine, error) {
		if s.broken.Load() {
			return transport.Machine{}, errors.New("the database cannot be read")
		}
		if machine, ok := s.paired.find(key); ok {
			return machine, nil
		}
		return transport.Machine{}, transport.ErrUnknownMachine
	}).Maybe()
	machines.EXPECT().PairingPending(mock.Anything).RunAndReturn(func(context.Context) (bool, error) {
		if s.pendingBroken.Load() {
			return false, errors.New("the codes cannot be read")
		}
		return s.pending.Load(), nil
	}).Maybe()
	s.network = mtls.New("127.0.0.1:0", s.keys, machines, zerolog.New(s.logs).Level(zerolog.DebugLevel))
	return s
}

func newKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)
	return key
}

func publicKey(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	return der
}

// certificate is a certificate of key, signed by signer, valid from notBefore for a day.
func certificate(t *testing.T, key, signer *ecdsa.PrivateKey, notBefore time.Time) tls.Certificate {
	t.Helper()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "laptop"},
		NotBefore: notBefore, NotAfter: notBefore.Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, signer)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// machine is the key store of a machine and the certificate it presents.
func machine(t *testing.T) (keystore.KeyStore, tls.Certificate) {
	t.Helper()
	keys := file.New(filepath.Join(t.TempDir(), "client"))
	cert, err := keys.Certificate(t.Context())
	require.NoError(t, err)
	return keys, cert
}

// pairMachine makes a machine and pairs it with the server as laptop.
func (s *server) pairMachine(t *testing.T) ([]byte, tls.Certificate) {
	t.Helper()
	keys, cert := machine(t)
	key, err := keys.PublicKey(t.Context())
	require.NoError(t, err)
	s.paired.pair(key, laptop)
	return key, cert
}

func (s *server) pin(t *testing.T) transport.Fingerprint {
	t.Helper()
	pin, err := s.network.Fingerprint(t.Context())
	require.NoError(t, err)
	return pin
}

// client returns a client of the server presenting cert, which pins the key of the server.
func (s *server) client(t *testing.T, cert tls.Certificate, tune ...func(*tls.Config)) *http.Client {
	t.Helper()
	conf := mtls.ClientConfig(cert, s.pin(t))
	for _, f := range tune {
		f(conf)
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: conf, DisableKeepAlives: true}}
}

// serve listens and serves, through the identification of the transport, an answer that tells the
// identity of each request, and returns the root URL. The routes answer "routes", the join "join".
func (s *server) serve(t *testing.T) (string, <-chan transport.Identity) {
	t.Helper()
	ln, err := s.network.Listen(t.Context())
	require.NoError(t, err)
	identities := make(chan transport.Identity, 16)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := transport.IdentityFrom(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		identities <- id
		_, _ = io.WriteString(w, "routes")
	})
	join := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, err := transport.JoiningKeyFrom(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		identities <- transport.Identity{Kind: transport.KindJoining, Key: key}
		_, _ = io.WriteString(w, "join")
	})
	listener := transport.Listener{Name: "network", Transport: s.network, Handler: handler, Join: join}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: transport.Handler(listener, zerolog.Nop())}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "https://" + ln.Addr().String(), identities
}

func get(t *testing.T, client *http.Client, url string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/v1/version", nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if err == nil {
		t.Cleanup(func() { _ = resp.Body.Close() })
	}
	return resp, err
}

func TestContract(t *testing.T) {
	transporttest.Run(t, func(t *testing.T) transporttest.Subject {
		s := newServer(t)
		key, cert := s.pairMachine(t)
		return transporttest.Subject{
			Transport: s.network,
			Client: func(t *testing.T, ln net.Listener) (*http.Client, string) {
				return s.client(t, cert), "https://" + ln.Addr().String()
			},
			Identity: transport.Identity{Kind: transport.KindMachine, Machine: laptop, Key: key},
			Stranger: func(t *testing.T, ln net.Listener) (*http.Client, string) {
				_, unknown := machine(t)
				return s.client(t, unknown), "https://" + ln.Addr().String()
			},
		}
	})
}

func TestLetsInAPairedMachineAndIdentifiesIt(t *testing.T) {
	s := newServer(t)
	key, cert := s.pairMachine(t)
	url, identities := s.serve(t)

	resp, err := get(t, s.client(t, cert), url)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "HTTP/1.1", resp.Proto)
	assert.Equal(t, "http/1.1", resp.TLS.NegotiatedProtocol)
	assert.Equal(t, uint16(tls.VersionTLS13), resp.TLS.Version)
	assert.Equal(t, transport.Identity{Kind: transport.KindMachine, Machine: laptop, Key: key}, <-identities)
}

func TestOnlyTheKeyOfACertificateCounts(t *testing.T) {
	s := newServer(t)
	key := newKey(t, elliptic.P256())
	s.paired.pair(publicKey(t, key), laptop)
	url, _ := s.serve(t)
	// Expired, signed by another key, named anything: its key alone is read.
	odd := certificate(t, key, newKey(t, elliptic.P256()), time.Now().Add(-48*time.Hour))

	resp, err := get(t, s.client(t, odd), url)

	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestRefusesAClientWithoutTheKeyOfAPairedMachine(t *testing.T) {
	s := newServer(t)
	removed, removedCert := s.pairMachine(t)
	s.paired.remove(removed)
	_, unknownCert := machine(t)
	p384 := newKey(t, elliptic.P384())
	url, identities := s.serve(t)

	for name, cert := range map[string]tls.Certificate{
		"no certificate":  {},
		"an unknown key":  unknownCert,
		"a removed key":   removedCert,
		"not a P-256 key": certificate(t, p384, p384, time.Now().Add(-time.Hour)),
	} {
		_, err := get(t, s.client(t, cert), url)

		require.Error(t, err, name)
	}
	assert.Empty(t, identities, "no request reached the handler")
	assert.Eventually(t, func() bool { return strings.Contains(s.logs.String(), "refuse a client") }, 5*time.Second, 10*time.Millisecond)
	logs := s.logs.String()
	assert.NotContains(t, logs, `"level":"warn"`, "a stranger is no news")
	assert.NotContains(t, logs, transport.FingerprintOf(removed).String(), "no key in the logs")
	assert.NotContains(t, logs, base64.StdEncoding.EncodeToString(removed))
}

func TestRefusesEveryClientWhenTheMachinesCannotBeRead(t *testing.T) {
	s := newServer(t)
	_, cert := s.pairMachine(t)
	s.broken.Store(true)
	url, _ := s.serve(t)

	_, err := get(t, s.client(t, cert), url)

	require.Error(t, err)
	assert.Eventually(t, func() bool { return strings.Contains(s.logs.String(), `"level":"warn"`) }, 5*time.Second, 10*time.Millisecond,
		"machines that cannot be read are worth a warning")
}

func TestLetsAMachineJoinWhileAPairingCodeIsPending(t *testing.T) {
	s := newServer(t)
	s.pending.Store(true)
	url, identities := s.serve(t)
	keys, cert := machine(t)
	key, err := keys.PublicKey(t.Context())
	require.NoError(t, err)

	resp, err := get(t, s.client(t, cert), url)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "join", string(body), "the join alone serves a machine that joins")
	assert.Equal(t, transport.Identity{Kind: transport.KindJoining, Key: key}, <-identities, "joining with the key it proved")
	_, err = get(t, s.client(t, tls.Certificate{}), url)
	require.Error(t, err, "a machine joins with a certificate of its key")

	s.pending.Store(false)
	_, err = get(t, s.client(t, cert), url)
	require.Error(t, err, "once no code is pending")
}

func TestRefusesAJoiningMachineWhenThePairingCodesCannotBeRead(t *testing.T) {
	s := newServer(t)
	s.pendingBroken.Store(true)
	url, _ := s.serve(t)
	_, cert := machine(t)

	_, err := get(t, s.client(t, cert), url)

	require.Error(t, err)
	assert.Eventually(t, func() bool { return strings.Contains(s.logs.String(), `"level":"warn"`) }, 5*time.Second, 10*time.Millisecond)
}

func TestRefusesTheRequestsOfAMachineRemovedSinceItsHandshake(t *testing.T) {
	s := newServer(t)
	key, cert := s.pairMachine(t)
	url, _ := s.serve(t)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: mtls.ClientConfig(cert, s.pin(t))}}
	t.Cleanup(client.CloseIdleConnections)
	first, err := get(t, client, url)
	require.NoError(t, err)
	_, _ = io.ReadAll(first.Body)
	require.NoError(t, first.Body.Close())
	require.Equal(t, http.StatusOK, first.StatusCode)

	s.paired.remove(key)
	var reused bool
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), http.MethodGet, url+"/v1/version", nil)
	require.NoError(t, err)
	second, err := client.Do(req)
	require.NoError(t, err)
	_ = second.Body.Close()

	assert.True(t, reused, "the connection kept alive carries the request")
	assert.Equal(t, http.StatusUnauthorized, second.StatusCode)
}

func TestChecksAResumedSessionAgain(t *testing.T) {
	s := newServer(t)
	key, cert := s.pairMachine(t)
	url, _ := s.serve(t)
	cache := tls.NewLRUClientSessionCache(4)
	client := s.client(t, cert, func(c *tls.Config) { c.ClientSessionCache = cache })
	first, err := get(t, client, url)
	require.NoError(t, err)
	_, _ = io.ReadAll(first.Body)
	resumed, err := get(t, client, url)
	require.NoError(t, err)
	require.True(t, resumed.TLS.DidResume, "the client resumes its session")
	_, _ = io.ReadAll(resumed.Body)

	s.paired.remove(key)
	_, err = get(t, client, url)

	require.Error(t, err, "a machine removed since is refused on a resumed session too")
}

func TestServesTLS13AndHTTP11Only(t *testing.T) {
	s := newServer(t)
	_, cert := s.pairMachine(t)
	url, _ := s.serve(t)

	_, tls12 := get(t, s.client(t, cert, func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 }), url)
	_, h2 := get(t, s.client(t, cert, func(c *tls.Config) { c.NextProtos = []string{"h2"} }), url)

	require.Error(t, tls12)
	require.Error(t, h2)
}

func TestTheFingerprintIsTheOneOfTheKeyOfTheServer(t *testing.T) {
	s := newServer(t)

	pin, err := s.network.Fingerprint(t.Context())

	require.NoError(t, err)
	key, err := s.keys.PublicKey(t.Context())
	require.NoError(t, err)
	assert.Equal(t, transport.FingerprintOf(key), pin)
}

func TestFailsWithoutTheKeyOfTheServerOrTheAddress(t *testing.T) {
	keys := keystoremocks.NewKeyStore(t)
	keys.EXPECT().Certificate(mock.Anything).Return(tls.Certificate{}, errors.New("locked")).Once()
	keys.EXPECT().PublicKey(mock.Anything).Return(nil, errors.New("locked")).Once()
	broken := mtls.New("127.0.0.1:0", keys, mocks.NewMachines(t), zerolog.Nop())

	_, err := broken.Listen(t.Context())
	require.ErrorContains(t, err, "read the certificate of the server: locked")
	_, err = broken.Fingerprint(t.Context())
	require.ErrorContains(t, err, "read the key of the server: locked")

	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })
	_, err = mtls.New(taken.Addr().String(), newServer(t).keys, mocks.NewMachines(t), zerolog.Nop()).Listen(t.Context())
	require.ErrorContains(t, err, "listen on")
}

func TestIdentifiesNoOneWithoutTLS(t *testing.T) {
	network := mtls.New(":7444", keystoremocks.NewKeyStore(t), mocks.NewMachines(t), zerolog.Nop())

	_, err := network.Identify(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	require.ErrorIs(t, err, transport.ErrUnauthenticated)
	assert.Equal(t, "mtls::7444", network.Address())
}

func TestTheClientRefusesAServerItDidNotPin(t *testing.T) {
	s := newServer(t)
	_, cert := s.pairMachine(t)
	url, identities := s.serve(t)
	other := transport.FingerprintOf([]byte("the key of another server"))
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: mtls.ClientConfig(cert, other)}}

	_, err := get(t, client, url)

	require.ErrorIs(t, err, transport.ErrUnpinnedServer)
	assert.Empty(t, identities, "no request left the machine")
}

func TestTheClientRefusesAServerBelowTLS13(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, cert := machine(t)
	pin := transport.FingerprintOf(srv.Certificate().RawSubjectPublicKeyInfo)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: mtls.ClientConfig(cert, pin)}}

	_, err := get(t, client, srv.URL)

	require.Error(t, err)
	assert.NotErrorIs(t, err, transport.ErrUnpinnedServer, "the version is refused before the key is read")
}
