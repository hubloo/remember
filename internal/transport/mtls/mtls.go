// Package mtls is the transport of the machines in mutual TLS: TLS 1.3 only, ALPN http/1.1. The
// server presents a self-signed certificate of its key, which a machine pins at pairing; every
// machine presents a self-signed certificate of its own key, which the server knows it by. On both
// sides only the public key of a certificate counts: no chain, date, name or self-signature is
// checked, while crypto/tls checks that each side holds the private half of the key it presents,
// by the signature of the handshake.
package mtls

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
)

// alpn is the one protocol the transport speaks over TLS.
const alpn = "http/1.1"

type mtls struct {
	address  string
	keys     keystore.KeyStore
	machines transport.Machines
	log      zerolog.Logger
}

// New returns the Network listening on address in mutual TLS, presenting the certificate of keys,
// the key store of the server. It lets in a machine whose certificate holds a key machines knows,
// and while a pairing code is pending, any machine that proves a P-256 key, to join.
func New(address string, keys keystore.KeyStore, machines transport.Machines, log zerolog.Logger) transport.Network {
	return &mtls{address: address, keys: keys, machines: machines, log: log}
}

func (m *mtls) Address() string {
	return "mtls:" + m.address
}

func (m *mtls) Fingerprint(ctx context.Context) (transport.Fingerprint, error) {
	der, err := m.keys.PublicKey(ctx)
	if err != nil {
		return transport.Fingerprint{}, fmt.Errorf("read the key of the server: %w", err)
	}
	return transport.FingerprintOf(der), nil
}

// Listen listens on the address in TLS, with the certificate of the key of the server, made on
// first use.
func (m *mtls) Listen(ctx context.Context) (net.Listener, error) {
	cert, err := m.keys.Certificate(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the certificate of the server: %w", err)
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", m.address)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", m.address, err)
	}
	return tls.NewListener(ln, m.config(cert)), nil
}

// config is the TLS configuration of the listener. Each handshake, a resumed one included, checks
// the client with the context of its connection.
func (m *mtls) config(cert tls.Certificate) *tls.Config {
	base := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{alpn},
		Certificates: []tls.Certificate{cert},
		// The certificates of the machines are their own, signed by no authority: the handshake
		// requires one and VerifyConnection reads its key alone.
		ClientAuth: tls.RequireAnyClientCert,
	}
	outer := base.Clone()
	outer.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		conf := base.Clone()
		ctx := hello.Context()
		// VerifyConnection runs when the client has shown its certificate but not yet proved it
		// holds its key: crypto/tls checks the signature of the handshake right after, and a client
		// that fails it never completes the handshake. admit only refuses early, so a stranger
		// reaches no HTTP; the identity of a request comes from Identify alone, once the handshake
		// proved the key. A client that presents the certificate of a key it does not hold learns
		// at most whether the server knows that key, by the alert that ends its handshake.
		conf.VerifyConnection = func(cs tls.ConnectionState) error { return m.admit(ctx, cs) }
		return conf, nil
	}
	return outer
}

// admit lets through the handshake a client Identify would identify, and refuses any other.
func (m *mtls) admit(ctx context.Context, cs tls.ConnectionState) error {
	_, err := m.identify(ctx, cs.PeerCertificates)
	if err == nil {
		return nil
	}
	// Anyone on the network may knock, with no certificate or one of any key: only machines that
	// cannot be read say something of the server.
	event := m.log.Debug()
	if !errors.Is(err, transport.ErrUnauthenticated) {
		event = m.log.Warn()
	}
	event.Err(err).Msg("refuse a client")
	return err
}

// Identify tells the machine of the key of the certificate of the connection of r, checked again
// for every request: a machine removed since its handshake is refused at its next request.
func (m *mtls) Identify(r *http.Request) (transport.Identity, error) {
	if r.TLS == nil {
		return transport.Identity{}, fmt.Errorf("a request without TLS: %w", transport.ErrUnauthenticated)
	}
	return m.identify(r.Context(), r.TLS.PeerCertificates)
}

// identify tells who holds the key of the first certificate of certs: the paired machine that
// holds it, or, while a pairing code is pending, a machine joining with it.
func (m *mtls) identify(ctx context.Context, certs []*x509.Certificate) (transport.Identity, error) {
	if len(certs) == 0 {
		return transport.Identity{}, fmt.Errorf("no certificate: %w", transport.ErrUnauthenticated)
	}
	key := bytes.Clone(certs[0].RawSubjectPublicKeyInfo)
	if _, err := keystore.ParsePublicKey(key); err != nil {
		return transport.Identity{}, fmt.Errorf("the key of the certificate: %w: %w", transport.ErrUnauthenticated, err)
	}
	machine, err := m.machines.ByKey(ctx, key)
	switch {
	case err == nil:
		return transport.Identity{Kind: transport.KindMachine, Machine: machine, Key: key}, nil
	case !errors.Is(err, transport.ErrUnknownMachine):
		return transport.Identity{}, fmt.Errorf("find the machine of a key: %w", err)
	}
	pending, err := m.machines.PairingPending(ctx)
	if err != nil {
		return transport.Identity{}, fmt.Errorf("tell whether a pairing code is pending: %w", err)
	}
	if !pending {
		return transport.Identity{}, fmt.Errorf("a key no machine holds: %w", transport.ErrUnauthenticated)
	}
	return transport.Identity{Kind: transport.KindJoining, Key: key}, nil
}

// ClientConfig returns the TLS configuration of a machine that reaches its server in mutual TLS:
// TLS 1.3 only, presenting cert, the certificate of the key of the machine, and accepting only a
// server whose key has the fingerprint pin, learnt at pairing; any other fails the handshake with
// ErrUnpinnedServer.
func ClientConfig(cert tls.Certificate, pin transport.Fingerprint) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{alpn},
		// The server asks for no authority: the machine presents its own certificate whatever the
		// request names.
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil },
		// The certificate of the server is its own, signed by no authority: VerifyConnection reads
		// its key alone, on a resumed session too.
		InsecureSkipVerify: true, //nolint:gosec // the key of the server is pinned below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || transport.FingerprintOf(cs.PeerCertificates[0].RawSubjectPublicKeyInfo) != pin {
				return transport.ErrUnpinnedServer
			}
			return nil
		},
	}
}
