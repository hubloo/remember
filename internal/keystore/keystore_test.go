package keystore_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/keystore"
)

func TestParsePublicKeyTakesAP256Key(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)

	got, err := keystore.ParsePublicKey(der)

	require.NoError(t, err)
	assert.True(t, got.Equal(&key.PublicKey))
}

func TestParsePublicKeyRefusesAnyOtherKey(t *testing.T) {
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)
	p384DER, err := x509.MarshalPKIXPublicKey(&p384.PublicKey)
	require.NoError(t, err)
	edPublic, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	edDER, err := x509.MarshalPKIXPublicKey(edPublic)
	require.NoError(t, err)
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&p256.PublicKey)
	require.NoError(t, err)
	// The same key with a NULL appended inside its outer SEQUENCE, which the parser of Go ignores.
	padded := append([]byte{der[0], der[1] + 2}, der[2:]...)
	padded = append(padded, 0x05, 0x00)
	_, err = x509.ParsePKIXPublicKey(padded)
	require.NoError(t, err, "the parser of Go takes the padded key")

	for name, der := range map[string][]byte{
		"not a key":        []byte("not a key"),
		"P-384":            p384DER,
		"Ed25519":          edDER,
		"another encoding": padded,
	} {
		_, err := keystore.ParsePublicKey(der)

		require.ErrorIs(t, err, keystore.ErrInvalidPublicKey, name)
	}
}
