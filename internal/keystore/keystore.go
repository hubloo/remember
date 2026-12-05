// Package keystore keeps the key of a machine: the ECDSA P-256 key that proves a machine to its
// server, or the server to its machines, made once and whose private half never leaves the machine.
package keystore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
)

var (
	// ErrInvalidKey is returned when a stored key is not an ECDSA P-256 private key.
	ErrInvalidKey = errors.New("INVALID_KEY")
	// ErrKeyExposed is returned when a stored key can be read by someone other than its owner.
	ErrKeyExposed = errors.New("KEY_EXPOSED")
	// ErrInvalidPublicKey is returned when a public key is not an ECDSA P-256 key in the one
	// encoding ParsePublicKey takes.
	ErrInvalidPublicKey = errors.New("INVALID_PUBLIC_KEY")
	// ErrNoKey is returned by a KeyStore opened to read alone when the key was never made, or is
	// gone.
	ErrNoKey = errors.New("NO_KEY")
)

// KeyStore keeps the key of a machine, made on first use: files today, the keychain later.
type KeyStore interface {
	// PublicKey returns the public half of the key, as the DER of its SubjectPublicKeyInfo: what a
	// pairing request carries, and what the server knows a machine by.
	PublicKey(ctx context.Context) ([]byte, error)
	// Certificate returns a self-signed certificate of the key, with the key to sign with, as TLS
	// presents it. Only its public key counts: nothing reads its names or its dates.
	Certificate(ctx context.Context) (tls.Certificate, error)
}

// ParsePublicKey returns the ECDSA P-256 key of der, the DER of a SubjectPublicKeyInfo with the
// uncompressed point, in its one standard encoding: the same key in another encoding is refused, so
// that a key has one fingerprint only.
func ParsePublicKey(der []byte) (*ecdsa.PublicKey, error) {
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPublicKey, err)
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("not a P-256 key: %w", ErrInvalidPublicKey)
	}
	canonical, err := x509.MarshalPKIXPublicKey(key)
	if err != nil || !bytes.Equal(der, canonical) {
		return nil, fmt.Errorf("not the standard encoding of the key: %w", ErrInvalidPublicKey)
	}
	return key, nil
}
