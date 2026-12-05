// Package transport serves the listeners of the server and tells each handler who its request
// comes from. A listener is a Transport, which accepts connections and identifies who makes each
// request, and the handler of its routes:
//
//   - unixsocket: the socket only the server's own account opens, for the administration and the
//     clients of that account, every request acting for the owner and the server's own machine;
//   - mtls: the network in mutual TLS, each machine known by the key of its certificate;
//   - cloudflare, later: plain HTTP on the loopback for cloudflared, each machine known by the
//     signature of each of its requests (RFC 9421). It is a Network too, and finds its machines
//     through Machines as mtls does.
package transport

import (
	"context"
	"errors"
	"net"
	"net/http"
)

var (
	// ErrUnauthenticated is returned when a request comes from no one the server knows.
	ErrUnauthenticated = errors.New("UNAUTHENTICATED")
	// ErrUnknownMachine is returned by Machines when no machine holds a key, or the machine that
	// held it has been removed.
	ErrUnknownMachine = errors.New("UNKNOWN_MACHINE")
	// ErrServerRunning is returned by Listen when another server already listens where it would.
	ErrServerRunning = errors.New("SERVER_RUNNING")
	// ErrFolderExposed is returned by Listen when the folder it listens in is open to others than
	// its owner.
	ErrFolderExposed = errors.New("FOLDER_EXPOSED")
	// ErrUnpinnedServer is returned to a machine when the server it reaches does not hold the key
	// it pinned at pairing.
	ErrUnpinnedServer = errors.New("UNPINNED_SERVER")
)

// Transport opens a listener the server is reached through, and tells who makes each request it
// serves.
type Transport interface {
	// Listen opens the listener.
	Listen(ctx context.Context) (net.Listener, error)
	// Address names where the transport listens, for the logs.
	Address() string
	// Identify tells who r, a request served on a listener of Listen, comes from: ErrUnauthenticated
	// when the transport knows no one it may serve; another error when it cannot tell.
	Identify(r *http.Request) (Identity, error)
}

// Network is the transport the machines reach the server through: mtls today, cloudflare later.
type Network interface {
	Transport
	// Fingerprint returns the fingerprint of the key that proves the server to its machines, which
	// a pairing code carries for the machine to pin.
	Fingerprint(ctx context.Context) (Fingerprint, error)
}

// Machines knows the machines of the server, for the transports to tell whom a request acts for.
// The people domain implements it.
type Machines interface {
	// Local returns the server's own machine and its owner, the person the server makes for its
	// account at its first start: every request of the Unix socket acts for them.
	Local(ctx context.Context) (Machine, error)
	// ByKey returns the machine whose public key is publicKey, the DER of its
	// SubjectPublicKeyInfo: ErrUnknownMachine when no machine holds it, or the machine that held it
	// has been removed.
	ByKey(ctx context.Context, publicKey []byte) (Machine, error)
	// PairingPending tells whether a pairing code waits to be used: while one does, a machine the
	// server does not know yet is let in to join, and to do nothing else.
	PairingPending(ctx context.Context) (bool, error)
}

// Sightings records the requests of the machines of the server, for the administration to tell
// when each was last seen. The people domain implements it.
type Sightings interface {
	// Seen records that m made a request just now. It returns at once: no request waits on what it
	// records, nor fails because of it.
	Seen(m Machine)
}
