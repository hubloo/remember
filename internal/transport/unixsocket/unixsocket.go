// Package unixsocket is the transport of the server's own account: a Unix socket in the folder of
// the server, which only that account opens, for its administration and the clients of that
// account. Every request on it acts for the owner, from the server's own machine.
package unixsocket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hubloo/remember/internal/transport"
)

// probeTimeout bounds the dial that checks whether a socket left behind still answers.
const probeTimeout = time.Second

type socket struct {
	path     string
	machines transport.Machines
}

// New returns the transport listening on the Unix socket at path, whose requests act for the local
// machine of machines.
func New(path string, machines transport.Machines) transport.Transport {
	return &socket{path: path, machines: machines}
}

func (s *socket) Address() string {
	return "unix:" + s.path
}

// Identify answers the owner and the server's own machine for every request, since the listener
// hands out the connections of the server's own account alone; an error when they cannot be read.
func (s *socket) Identify(r *http.Request) (transport.Identity, error) {
	local, err := s.machines.Local(r.Context())
	if err != nil {
		return transport.Identity{}, fmt.Errorf("find the machine of the server: %w", err)
	}
	return transport.Identity{Kind: transport.KindLocal, Machine: local}, nil
}

// Listen creates the folder of the socket for its owner alone, replaces a socket a dead server
// left behind, and opens the socket for its owner alone. The listener hands out only the
// connections of processes of the same user.
func (s *socket) Listen(ctx context.Context) (net.Listener, error) {
	if err := makeDir(filepath.Dir(s.path)); err != nil {
		return nil, err
	}
	if err := removeStale(ctx, s.path); err != nil {
		return nil, err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", s.path)
	if err != nil {
		return nil, fmt.Errorf("open the socket: %w", err)
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("restrict the socket to its owner: %w", err)
	}
	return &listener{Listener: ln, uid: os.Getuid(), peer: peerUID}, nil
}

// makeDir makes the folder of the socket for its owner alone, and refuses one that exists open to
// others: whoever can write in it could put their own socket in place of the server's.
func makeDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the folder of the socket: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspect the folder of the socket: %w", err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("%s has the mode %04o, open to others than its owner, where the folder of the socket has 0700: %w", dir, perm, transport.ErrFolderExposed)
	}
	return nil
}

// removeStale removes the socket a dead server left behind, which refuses connections, and refuses
// to remove anything else: a socket that still answers, where another server runs, or one it
// cannot tell about.
func removeStale(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect the path of the socket: %w", err)
	}
	if info.Mode()&fs.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(probeCtx, "unix", path)
	if err == nil {
		_ = conn.Close()
		return fmt.Errorf("another remember server answers on %s: %w", path, transport.ErrServerRunning)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return fmt.Errorf("probe the socket left on %s: %w", path, err)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove the socket left behind: %w", err)
	}
	return nil
}

// listener hands out only the connections of the user uid, whose peer it reads with peer.
type listener struct {
	net.Listener
	uid  int
	peer func(net.Conn) (int, error)
}

// Accept returns the next connection of the user and closes those of anyone else, or whose peer
// cannot be read. The mode of the socket already keeps others out; the check holds even when that
// mode is loosened.
func (l *listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err //nolint:wrapcheck // http.Server inspects the error of the listener
		}
		if uid, err := l.peer(conn); err == nil && uid == l.uid {
			return conn, nil
		}
		_ = conn.Close()
	}
}
