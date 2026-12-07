package client_test

import (
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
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

// The media types of the API.
const (
	jsonType     = "application/json"
	protobufType = "application/x-protobuf"
)

// laptop is the machine the network of the tests knows, paired for its person.
var laptop = transport.Machine{ID: 2, PersonID: 1}

// newHome returns a home folder short enough for its socket, removed when the test ends.
func newHome(t *testing.T) config.Home {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "remember-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return config.Home{Dir: dir}
}

// longHome returns a home folder whose socket is longer than a Unix socket takes, as a host keeps
// the home of each of its people deep in its own folder, removed when the test ends.
func longHome(t *testing.T) config.Home {
	t.Helper()
	home := config.Home{Dir: filepath.Join(newHome(t).Dir, strings.Repeat("h", config.MaxSocketPath))}
	require.Greater(t, len(home.Socket()), config.MaxSocketPath)
	return home
}

// newAdmin returns the Admin of the server of home, over its socket.
func newAdmin(t *testing.T, home config.Home, opts ...client.Option) client.Admin {
	t.Helper()
	admin, err := client.NewAdmin(home, opts...)
	require.NoError(t, err)
	return admin
}

// machineKeys is the key store of the machine of home, in the folder of its client.
func machineKeys(home config.Home) keystore.KeyStore {
	return file.New(home.ClientDir())
}

// serveSocket serves handler on the Unix socket of home until the test ends.
func serveSocket(t *testing.T, home config.Home, handler http.Handler) {
	t.Helper()
	require.NoError(t, os.MkdirAll(home.ServerDir(), 0o700))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", home.Socket())
	require.NoError(t, err)
	serve(t, ln, handler)
}

// serve serves handler on ln until the test ends.
func serve(t *testing.T, ln net.Listener, handler http.Handler) {
	t.Helper()
	// The handshakes the tests refuse are no news.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
}

// network is a server of the network of the tests in mutual TLS, through the transport of the
// server: it knows the machines paired with it, and lets an unknown one join while a code is
// pending.
type network struct {
	transport transport.Network
	keys      keystore.KeyStore
	paired    atomic.Pointer[[]byte]
	pending   atomic.Bool
	url       string
}

// newNetwork serves handler to the paired machine over mutual TLS.
func newNetwork(t *testing.T, handler http.Handler) *network {
	t.Helper()
	return listen(t, transport.Listener{Handler: handler})
}

// listen serves the handlers of l over mutual TLS, through the transport of the server.
func listen(t *testing.T, l transport.Listener) *network {
	t.Helper()
	n := &network{keys: file.New(filepath.Join(t.TempDir(), "tls"))}
	machines := mocks.NewMachines(t)
	machines.EXPECT().ByKey(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key []byte) (transport.Machine, error) {
		if paired := n.paired.Load(); paired != nil && string(*paired) == string(key) {
			return laptop, nil
		}
		return transport.Machine{}, transport.ErrUnknownMachine
	}).Maybe()
	machines.EXPECT().PairingPending(mock.Anything).RunAndReturn(func(context.Context) (bool, error) {
		return n.pending.Load(), nil
	}).Maybe()
	n.transport = mtls.New("127.0.0.1:0", n.keys, machines, zerolog.Nop())
	ln, err := n.transport.Listen(t.Context())
	require.NoError(t, err)
	l.Name, l.Transport = "network", n.transport
	serve(t, ln, transport.Handler(l, zerolog.Nop()))
	n.url = "https://" + ln.Addr().String()
	return n
}

// pin is the fingerprint of the key of the server.
func (n *network) pin(t *testing.T) transport.Fingerprint {
	t.Helper()
	pin, err := n.transport.Fingerprint(t.Context())
	require.NoError(t, err)
	return pin
}

// pair pairs the machine of keys with the server.
func (n *network) pair(t *testing.T, keys keystore.KeyStore) {
	t.Helper()
	key, err := keys.PublicKey(t.Context())
	require.NoError(t, err)
	n.paired.Store(&key)
}

// pairHome pairs the machine of home with the server, and writes its pairing.
func (n *network) pairHome(t *testing.T, home config.Home) {
	t.Helper()
	n.pair(t, machineKeys(home))
	require.NoError(t, client.WritePairing(home.ClientDir(), client.Pairing{
		Server:    n.url,
		Mode:      config.NetworkMTLS,
		ServerKey: n.pin(t),
		Machine:   client.Machine{ID: uint64(laptop.ID), Name: "laptop"},
		Person:    client.Person{ID: uint64(laptop.PersonID), Name: "ada"},
	}))
}

// readMessage reads the body of r into m, in its Content-Type.
func readMessage(r *http.Request, m proto.Message) error {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	return decodeMessage(r.Header.Get("Content-Type"), data, m)
}

// decodeMessage reads data into m, in the media type of contentType.
func decodeMessage(contentType string, data []byte, m proto.Message) error {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return err
	}
	switch mediaType {
	case jsonType:
		return protojson.Unmarshal(data, m)
	case protobufType:
		return proto.Unmarshal(data, m)
	}
	return errors.New("no media type of the api")
}

// assertMessage asserts that got is the message want.
func assertMessage(t *testing.T, want, got proto.Message) {
	t.Helper()
	assert.Truef(t, proto.Equal(want, got), "want %v\ngot  %v", want, got)
}

// writeMessage answers m with status, in the media type r accepts, as the server does: JSON with
// the names of the schema and every field.
func writeMessage(w http.ResponseWriter, r *http.Request, status int, m proto.Message) {
	var (
		data []byte
		err  error
	)
	mediaType := jsonType
	if r.Header.Get("Accept") == protobufType {
		mediaType = protobufType
		data, err = proto.Marshal(m)
	} else {
		data, err = protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(m)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// writeError answers the Error of code with status.
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeMessage(w, r, status, &rememberv1.Error{Code: code, Message: message})
}

// version answers the version of a server that serves v1.
func version(w http.ResponseWriter, r *http.Request) {
	writeMessage(w, r, http.StatusOK, &rememberv1.GetVersionResponse{Version: "1.2.3", ApiVersions: []string{"v1"}})
}
