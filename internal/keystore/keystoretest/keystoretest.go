// Package keystoretest is the contract every KeyStore passes.
package keystoretest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/keystore"
)

// Run runs the contract against the KeyStores open returns, each one new and empty.
func Run(t *testing.T, open func(t *testing.T) keystore.KeyStore) {
	t.Helper()

	t.Run("makes a P-256 key in its standard encoding", func(t *testing.T) {
		der, err := open(t).PublicKey(t.Context())

		require.NoError(t, err)
		_, err = keystore.ParsePublicKey(der)
		require.NoError(t, err)
	})

	t.Run("returns the same key every time", func(t *testing.T) {
		store := open(t)

		first, err := store.PublicKey(t.Context())
		require.NoError(t, err)
		second, err := store.PublicKey(t.Context())
		require.NoError(t, err)

		assert.Equal(t, first, second)
	})

	t.Run("gives each store its own key", func(t *testing.T) {
		first, err := open(t).PublicKey(t.Context())
		require.NoError(t, err)
		second, err := open(t).PublicKey(t.Context())
		require.NoError(t, err)

		assert.NotEqual(t, first, second)
	})

	t.Run("agrees on one key when first asked at once", func(t *testing.T) {
		store := open(t)
		const callers = 8
		keys := make([][]byte, callers)
		errs := make([]error, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Go(func() { keys[i], errs[i] = store.PublicKey(t.Context()) })
		}
		wg.Wait()

		require.NoError(t, errors.Join(errs...))
		for _, key := range keys[1:] {
			assert.Equal(t, keys[0], key)
		}
	})

	t.Run("keeps its key from the callers", func(t *testing.T) {
		store := open(t)
		der, err := store.PublicKey(t.Context())
		require.NoError(t, err)
		kept := append([]byte(nil), der...)

		der[0] ^= 0xff
		again, err := store.PublicKey(t.Context())

		require.NoError(t, err)
		assert.Equal(t, kept, again)
	})

	t.Run("certifies its key, self-signed", func(t *testing.T) {
		store := open(t)
		der, err := store.PublicKey(t.Context())
		require.NoError(t, err)

		cert, err := store.Certificate(t.Context())

		require.NoError(t, err)
		require.Len(t, cert.Certificate, 1, "one certificate, no chain")
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		require.NoError(t, err)
		assert.Equal(t, der, leaf.RawSubjectPublicKeyInfo)
		require.NoError(t, leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature), "signed by its own key")
		if cert.Leaf != nil {
			assert.Equal(t, cert.Certificate[0], cert.Leaf.Raw)
		}
	})

	t.Run("signs with the key it certifies", func(t *testing.T) {
		store := open(t)
		cert, err := store.Certificate(t.Context())
		require.NoError(t, err)
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		require.NoError(t, err)
		signer, ok := cert.PrivateKey.(crypto.Signer)
		require.True(t, ok, "the private key of the certificate signs")
		digest := sha256.Sum256([]byte("remember"))

		sig, err := signer.Sign(rand.Reader, digest[:], crypto.SHA256)

		require.NoError(t, err)
		public, ok := leaf.PublicKey.(*ecdsa.PublicKey)
		require.True(t, ok)
		assert.True(t, ecdsa.VerifyASN1(public, digest[:], sig))
	})

	t.Run("keeps its certificate from the callers", func(t *testing.T) {
		store := open(t)
		cert, err := store.Certificate(t.Context())
		require.NoError(t, err)
		kept := append([]byte(nil), cert.Certificate[0]...)

		cert.Certificate[0][0] ^= 0xff
		again, err := store.Certificate(t.Context())

		require.NoError(t, err)
		assert.Equal(t, kept, again.Certificate[0])
	})
}
