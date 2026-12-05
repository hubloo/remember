package machine_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/mtls"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// secret is the secret of the pairing code of the tests.
var secret = bytes.Repeat([]byte{7}, client.SecretSize)

// laptop is the machine the network of the tests knows once it joined.
var laptop = transport.Machine{ID: 2, PersonID: 1}

// api is the routes of the API a server of the tests answers, by their pattern: the version of a
// server of the api v1 unless it gives another.
type api map[string]http.HandlerFunc

// versionRoute is the pattern of the version of the server.
const versionRoute = "GET /v1/version"

func (a api) handler() http.Handler {
	mux := http.NewServeMux()
	if _, ok := a[versionRoute]; !ok {
		mux.HandleFunc(versionRoute, serving("v1"))
	}
	for pattern, handler := range a {
		mux.HandleFunc(pattern, handler)
	}
	return mux
}

// serving answers the version of a server of the apis given.
func serving(apis ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeMessage(w, r, http.StatusOK, &rememberv1.GetVersionResponse{Version: "v0.3.0", Go: "go1.27.1", ApiVersions: apis})
	}
}

// serveSocket serves routes on the Unix socket of home until the test ends: the server of this
// machine, which a machine paired with none reaches.
func serveSocket(t *testing.T, home config.Home, routes api) {
	t.Helper()
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", home.Socket())
	require.NoError(t, err)
	serve(t, ln, routes.handler())
}

// serve serves handler on ln until the test ends, and returns the server.
func serve(t *testing.T, ln net.Listener, handler http.Handler) *http.Server {
	t.Helper()
	// The handshakes the tests refuse are no news.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// network is a server of the network in mutual TLS, through the transport of the server: it knows
// the machine that joined it, and lets an unknown one join while a code is pending.
type network struct {
	transport transport.Network
	paired    atomic.Pointer[[]byte]
	pending   atomic.Bool
	// used is set once a machine joined with the code, which serves once.
	used atomic.Bool
	// limited makes the join refuse every machine as one among too many.
	limited atomic.Bool
	// invalid makes the join refuse every request as not valid.
	invalid atomic.Bool
	// person is the name of the person a machine joins for: ada when nil.
	person atomic.Pointer[string]
	url    string
	server *http.Server
}

// newNetwork serves routes to the machines over mutual TLS, and the join to a machine with the code
// of the tests while one is pending.
func newNetwork(t *testing.T, routes api) *network {
	t.Helper()
	n := &network{}
	machines := mocks.NewMachines(t)
	machines.EXPECT().ByKey(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key []byte) (transport.Machine, error) {
		if paired := n.paired.Load(); paired != nil && bytes.Equal(*paired, key) {
			return laptop, nil
		}
		return transport.Machine{}, transport.ErrUnknownMachine
	}).Maybe()
	machines.EXPECT().PairingPending(mock.Anything).RunAndReturn(func(context.Context) (bool, error) {
		return n.pending.Load(), nil
	}).Maybe()
	n.transport = mtls.New("127.0.0.1:0", file.New(filepath.Join(t.TempDir(), "tls")), machines, zerolog.Nop())
	ln, err := n.transport.Listen(t.Context())
	require.NoError(t, err)
	l := transport.Listener{Name: "network", Transport: n.transport, Handler: routes.handler(), Join: http.HandlerFunc(n.join)}
	n.server = serve(t, ln, transport.Handler(l, zerolog.Nop()))
	n.url = "https://" + ln.Addr().String()
	return n
}

// stop stops the server: nothing listens at its address any more.
func (n *network) stop(t *testing.T) {
	t.Helper()
	require.NoError(t, n.server.Close())
}

// join pairs the machine that proves its key with the code of the tests, as the server does.
func (n *network) join(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.JoinRequest{}
	if r.URL.Path != "/v1/join" || readMessage(r, req) != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "no such route")
		return
	}
	if n.limited.Load() {
		writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "too many joins")
		return
	}
	if n.invalid.Load() {
		writeError(w, r, http.StatusBadRequest, "INVALID_ARGUMENT", "the name is \x1b]52;c;cm0gLXJmIH4=\x07refused\x1b[2J")
		return
	}
	key, err := transport.JoiningKeyFrom(r.Context())
	if err != nil || !bytes.Equal(key, req.GetPublicKey()) || req.GetCodeId() != "code-1" || !bytes.Equal(req.GetSecret(), secret) ||
		!n.used.CompareAndSwap(false, true) {
		writeError(w, r, http.StatusUnauthorized, "PAIRING_REFUSED", "the pairing is refused")
		return
	}
	n.pending.Store(false)
	n.paired.Store(&key)
	person := "ada"
	if name := n.person.Load(); name != nil {
		person = *name
	}
	writeMessage(w, r, http.StatusOK, &rememberv1.JoinResponse{
		Person:  &rememberv1.Person{Id: uint64(laptop.PersonID), Name: person},
		Machine: &rememberv1.Machine{Id: uint64(laptop.ID), Name: req.GetMachineName()},
	})
}

// code is a pairing code of the server, pending until a machine joins with it.
func (n *network) code(t *testing.T) string {
	t.Helper()
	n.pending.Store(true)
	pin, err := n.transport.Fingerprint(t.Context())
	require.NoError(t, err)
	return encodeCode(t, &rememberv1.PairingCode{
		Address: n.url, Mode: rememberv1.NetworkMode_NETWORK_MODE_MTLS, ServerKeyId: pin.String(),
		CodeId: "code-1", Secret: secret,
	})
}

// pairHome pairs the machine of home with the server, and writes its pairing, as a join does.
func (n *network) pairHome(t *testing.T, home config.Home) {
	t.Helper()
	key, err := machineKeys(home).PublicKey(t.Context())
	require.NoError(t, err)
	n.paired.Store(&key)
	pin, err := n.transport.Fingerprint(t.Context())
	require.NoError(t, err)
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server: n.url, Mode: config.NetworkMTLS, ServerKey: pin,
		Machine: client.Machine{ID: uint64(laptop.ID), Name: "laptop"},
		Person:  client.Person{ID: uint64(laptop.PersonID), Name: "ada"},
	}))
}

// exposePairing pairs the machine of home with a server, then lets others write its pairing.
func exposePairing(t *testing.T, home config.Home) {
	t.Helper()
	newNetwork(t, api{}).pairHome(t, home)
	require.NoError(t, os.Chmod(filepath.Join(home.ClientDir(), client.PairingFile), 0o666)) //nolint:gosec // the test exposes it
}

// machineKeys is the key store of the machine of home, in the folder of its client.
func machineKeys(home config.Home) keystore.KeyStore {
	return file.New(home.ClientDir())
}

// encodeCode returns the text of code, as the server makes it.
func encodeCode(t *testing.T, code *rememberv1.PairingCode) string {
	t.Helper()
	raw, err := proto.Marshal(code)
	require.NoError(t, err)
	return client.CodePrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// readMessage reads the JSON body of r into m.
func readMessage(r *http.Request, m proto.Message) error {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	return protojson.Unmarshal(data, m)
}

// writeMessage answers m with status in JSON, as the server does: the names of the schema and
// every field.
func writeMessage(w http.ResponseWriter, _ *http.Request, status int, m proto.Message) {
	data, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(m)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// writeError answers the Error of code with status.
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeMessage(w, r, status, &rememberv1.Error{Code: code, Message: message})
}
