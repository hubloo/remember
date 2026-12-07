package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mtls"
	"github.com/hubloo/remember/internal/transport/unixsocket"
)

// localBase is the root URL of the requests of the Unix socket, whose host names nothing.
const localBase = "http://remember"

// dialTimeout bounds the dial of a connection, the TLS handshake included. The connection is the
// client's, kept for the calls after the one that opens it: its dial goes on without the deadline
// of that call, and ends within this bound.
var dialTimeout = 10 * time.Second

// ErrForeignServer is returned when the Unix socket of the server is served by a process of
// another user: whoever runs it is not the server of this account, and is sent nothing.
var ErrForeignServer = errors.New("FOREIGN_SERVER")

// New returns the Client of the server this machine is paired with, as the pairing in the folder
// of the client of home says, presenting the key of keys; or, when the machine is paired with none,
// the Client of the server of this machine, over the Unix socket of home, which a home whose socket
// does not fit refuses (config.ErrInvalidHome). It reads the pairing alone: the key is read by the
// first call.
func New(home config.Home, keys keystore.KeyStore, opts ...Option) (Client, error) {
	o := optionsOf(opts)
	p, err := ReadPairing(home.ClientDir())
	if errors.Is(err, ErrNotPaired) {
		c, err := local(home, o)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	return paired(p.Server, p.ServerKey, keys, o), nil
}

// NewAdmin returns the Admin of the server of this machine, over the Unix socket of home: the
// administration is served there alone. A home whose socket does not fit is refused
// (config.ErrInvalidHome).
func NewAdmin(home config.Home, opts ...Option) (Admin, error) {
	c, err := local(home, optionsOf(opts))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// local returns the client of the server of this machine, over the Unix socket of home, which a
// process of the user the client runs as must serve. A socket too long to dial is refused here,
// before any call, rather than by the system at each one.
func local(home config.Home, o options) (*client, error) {
	if err := home.CheckSocket(); err != nil {
		return nil, err
	}
	path := home.Socket()
	dialer := net.Dialer{Timeout: dialTimeout}
	uid := userID()
	return newClient(localBase, &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, "unix", path)
			if err != nil {
				return nil, fmt.Errorf("dial: %w", err)
			}
			if err := checkPeer(conn, uid); err != nil {
				_ = conn.Close()
				return nil, &machineError{err}
			}
			return conn, nil
		},
	}, o), nil
}

// checkPeer refuses conn, a connection to the socket of the server, when a process of another user
// than uid serves it.
func checkPeer(conn net.Conn, uid int) error {
	peer, err := unixsocket.PeerUID(conn)
	if err != nil {
		return fmt.Errorf("tell who serves the socket of the server: %w", err)
	}
	if peer != uid {
		return fmt.Errorf("%w: the socket of the server is served by the user %d, and remember runs as %d", ErrForeignServer, peer, uid)
	}
	return nil
}

// paired returns the client of the server at server, over mutual TLS: it presents the certificate
// of keys, and accepts only a server that proves it holds the key of the fingerprint pin.
func paired(server string, pin transport.Fingerprint, keys keystore.KeyStore, o options) *client {
	bound := dialTimeout
	return newClient(server, &http.Transport{
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, bound)
			defer cancel()
			return dialTLS(ctx, network, address, pin, keys)
		},
	}, o)
}

// dialTLS opens a connection to the server at address, over mutual TLS.
func dialTLS(ctx context.Context, network, address string, pin transport.Fingerprint, keys keystore.KeyStore) (net.Conn, error) {
	cert, err := keys.Certificate(ctx)
	if err != nil {
		return nil, &machineError{fmt.Errorf("read the certificate of this machine: %w", err)}
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	cfg := mtls.ClientConfig(cert, pin)
	if host, _, err := net.SplitHostPort(address); err == nil {
		cfg.ServerName = host
	}
	// The certificate of the server is checked before the server proves it holds its key: a
	// handshake that fails after it was, but for the connection lost, is a server that shows the
	// pinned certificate without its key.
	var shown atomic.Bool
	verify := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if err := verify(cs); err != nil {
			return err
		}
		shown.Store(true)
		return nil
	}
	tlsConn := tls.Client(conn, cfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		if shown.Load() && !lost(err) {
			return nil, fmt.Errorf("a server that shows the pinned certificate without its key: %w", transport.ErrUnpinnedServer)
		}
		return nil, &handshakeError{err}
	}
	return tlsConn, nil
}

// lost tells whether err is a connection lost, or out of time, rather than what the server sent.
func lost(err error) bool {
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed),
		errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && !refused(opErr)
}
