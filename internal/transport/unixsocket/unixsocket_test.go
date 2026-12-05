package unixsocket_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/transporttest"
	"github.com/hubloo/remember/internal/transport/unixsocket"
)

// shortDir returns a folder whose paths stay under the length limit of a Unix socket.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rem")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// ownMachine is the server's own machine, of its owner.
var ownMachine = transport.Machine{ID: 1, PersonID: 1}

// newSocket returns the socket at path, whose machines answer ownMachine.
func newSocket(t *testing.T, path string) transport.Transport {
	t.Helper()
	machines := mocks.NewMachines(t)
	machines.EXPECT().Local(mock.Anything).Return(ownMachine, nil).Maybe()
	return unixsocket.New(path, machines)
}

// client returns a client of the socket at path.
func client(path string) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
}

func TestContract(t *testing.T) {
	transporttest.Run(t, func(t *testing.T) transporttest.Subject {
		path := filepath.Join(shortDir(t), "remember.sock")
		return transporttest.Subject{
			Transport: newSocket(t, path),
			Client: func(*testing.T, net.Listener) (*http.Client, string) {
				return client(path), "http://remember"
			},
			Identity: transport.Identity{Kind: transport.KindLocal, Machine: ownMachine},
			Stranger: func(_ *testing.T, ln net.Listener) (*http.Client, string) {
				// The listener reads every peer as a process of another account.
				another := func(net.Conn) (int, error) { return os.Getuid() + 1, nil }
				unixsocket.WithPeer(ln, os.Getuid(), another)
				return client(path), "http://remember"
			},
		}
	})
}

func TestIdentifiesEveryRequestAsTheOwnerOnTheServersMachine(t *testing.T) {
	id, err := newSocket(t, "/tmp/r.sock").Identify(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	require.NoError(t, err)
	assert.Equal(t, transport.Identity{Kind: transport.KindLocal, Machine: ownMachine}, id)
}

func TestAnswersUnavailableWhenTheMachineOfTheServerCannotBeRead(t *testing.T) {
	machines := mocks.NewMachines(t)
	machines.EXPECT().Local(mock.Anything).Return(transport.Machine{}, errors.New("the database cannot be read"))
	socket := unixsocket.New("/tmp/r.sock", machines)
	w := httptest.NewRecorder()
	reached := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a refused request reached the handler") })

	transport.Handler(transport.Listener{Transport: socket, Handler: reached}, zerolog.Nop()).
		ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Empty(t, w.Body.String())
}

func TestListenOpensASocketForItsOwnerOnly(t *testing.T) {
	path := filepath.Join(shortDir(t), "server", "remember.sock")
	tr := newSocket(t, path)

	ln, err := tr.Listen(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&fs.ModeSocket)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), dir.Mode().Perm())
	assert.Equal(t, "unix:"+path, tr.Address())
}

func TestListenReplacesTheSocketOfADeadServer(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	stale, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	require.NoError(t, err)
	// A server that died leaves its socket file behind: keep the file, drop the listener.
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	require.FileExists(t, path)

	ln, err := newSocket(t, path).Listen(t.Context())

	require.NoError(t, err)
	_ = ln.Close()
}

func TestListenRefusesTheSocketOfALiveServer(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	first, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close() })

	_, err = newSocket(t, path).Listen(t.Context())

	require.ErrorIs(t, err, transport.ErrServerRunning)
	require.ErrorContains(t, err, "another remember server answers")
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", path)
	require.NoError(t, err, "the first keeps its socket")
	_ = conn.Close()
}

func TestListenTakesOverOnceTheFirstServerStops(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	first, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	require.NoError(t, first.Close())

	second, err := newSocket(t, path).Listen(t.Context())

	require.NoError(t, err)
	_ = second.Close()
}

func TestListenRefusesToRemoveAFile(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	require.NoError(t, os.WriteFile(path, []byte("keep"), 0o600))

	_, err := newSocket(t, path).Listen(t.Context())

	require.ErrorContains(t, err, "is not a socket")
	assert.FileExists(t, path)
}

func TestListenLeavesASocketItCannotProbe(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	stale, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	require.NoError(t, err)
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	// A socket no one may connect to says nothing of the server behind it.
	require.NoError(t, os.Chmod(path, 0o000))

	_, err = newSocket(t, path).Listen(t.Context())

	require.ErrorContains(t, err, "probe the socket left on")
	require.NotErrorIs(t, err, transport.ErrServerRunning)
	_, err = os.Lstat(path)
	require.NoError(t, err, "the socket is left where it is")
}

func TestListenRefusesAFolderOpenToOthers(t *testing.T) {
	dir := filepath.Join(shortDir(t), "server")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o755))
	path := filepath.Join(dir, "remember.sock")

	_, err := newSocket(t, path).Listen(t.Context())

	require.ErrorIs(t, err, transport.ErrFolderExposed)
	require.ErrorContains(t, err, "0755")
	assert.NoFileExists(t, path)
}

func TestListenFailsWhenTheFolderCannotBeCreated(t *testing.T) {
	file := filepath.Join(shortDir(t), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	_, err := newSocket(t, filepath.Join(file, "remember.sock")).Listen(t.Context())

	require.ErrorContains(t, err, "create the folder of the socket")
}

func TestListenFailsWhenThePathCannotBeInspected(t *testing.T) {
	dir := filepath.Join(shortDir(t), "server")
	require.NoError(t, os.Mkdir(dir, 0o700))
	// A folder its owner cannot search: nothing in it can be looked at.
	require.NoError(t, os.Chmod(dir, 0o600))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := newSocket(t, filepath.Join(dir, "remember.sock")).Listen(t.Context())

	require.ErrorContains(t, err, "inspect the path of the socket")
}

func TestListenFailsWhenTheSocketOfADeadServerCannotBeRemoved(t *testing.T) {
	dir := filepath.Join(shortDir(t), "server")
	require.NoError(t, os.Mkdir(dir, 0o700))
	path := filepath.Join(dir, "remember.sock")
	stale, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", path)
	require.NoError(t, err)
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	require.NoError(t, stale.Close())
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err = newSocket(t, path).Listen(t.Context())

	require.ErrorContains(t, err, "remove the socket left behind")
}

func TestListenFailsOnAPathTooLongForASocket(t *testing.T) {
	long := filepath.Join(shortDir(t), strings.Repeat("d", 120), "remember.sock")

	_, err := newSocket(t, long).Listen(t.Context())

	require.ErrorContains(t, err, "open the socket")
}

// serve accepts the connections of ln until it closes and hands them to accepted.
func serve(t *testing.T, ln net.Listener) <-chan net.Conn {
	t.Helper()
	accepted := make(chan net.Conn, 1)
	go func() {
		defer close(accepted)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return accepted
}

func dial(t *testing.T, path string) net.Conn {
	t.Helper()
	client, err := (&net.Dialer{}).DialContext(t.Context(), "unix", path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestAcceptHandsOutTheConnectionsOfTheSameUser(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	ln, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	accepted := serve(t, ln)

	dial(t, path)

	select {
	case conn := <-accepted:
		uid, err := unixsocket.PeerUID(conn)
		require.NoError(t, err)
		assert.Equal(t, os.Getuid(), uid)
		_ = conn.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the connection was never accepted")
	}
}

// requireRefused fails unless the server closes the connection of client without handing it out.
func requireRefused(t *testing.T, client net.Conn, accepted <-chan net.Conn) {
	t.Helper()
	require.NoError(t, client.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err := client.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
	select {
	case conn := <-accepted:
		t.Fatalf("the connection was handed out: %v", conn.RemoteAddr())
	default:
	}
}

func TestAcceptClosesTheConnectionsOfAnotherUser(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	ln, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	accepted := serve(t, unixsocket.WithPeer(ln, os.Getuid()+1, unixsocket.PeerUID))

	requireRefused(t, dial(t, path), accepted)
}

func TestAcceptClosesAConnectionWhosePeerCannotBeRead(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	ln, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	unreadable := func(net.Conn) (int, error) { return 0, errors.New("unreadable") }
	accepted := serve(t, unixsocket.WithPeer(ln, os.Getuid(), unreadable))

	requireRefused(t, dial(t, path), accepted)
}

func TestPeerUIDRefusesAConnectionOtherThanUnix(t *testing.T) {
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })

	_, err := unixsocket.PeerUID(server)

	require.Error(t, err)
}

func TestPeerUIDFailsOnAClosedConnection(t *testing.T) {
	path := filepath.Join(shortDir(t), "remember.sock")
	ln, err := newSocket(t, path).Listen(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	conn := dial(t, path)
	require.NoError(t, conn.Close())

	_, err = unixsocket.PeerUID(conn)

	require.ErrorContains(t, err, "reach the socket of the connection")
}
