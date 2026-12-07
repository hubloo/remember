// Package secrettest is the contract every Keys and every Sealer passes, and the fake the tests of
// others read the keys of the providers from.
package secrettest

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
)

// Run runs the contract against the Keys open returns, each one new and empty.
func Run(t *testing.T, open func(t *testing.T) secret.Keys) {
	t.Helper()

	t.Run("has no key for a provider never given one", func(t *testing.T) {
		key, ok, err := open(t).Key(t.Context(), "claude")

		require.NoError(t, err)
		assert.False(t, ok)
		assert.Empty(t, key)
	})

	t.Run("returns the key it keeps", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-example-0123456789"))

		key, ok, err := keys.Key(t.Context(), "claude")

		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "sk-example-0123456789", key)
	})

	t.Run("keeps the key set last", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-first"))
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-second"))

		key, ok, err := keys.Key(t.Context(), "claude")

		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "sk-second", key)
	})

	t.Run("keeps the key of each provider apart", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-claude"))
		require.NoError(t, keys.Set(t.Context(), "other", "sk-other"))

		removed, err := keys.Remove(t.Context(), "claude")
		require.NoError(t, err)
		require.True(t, removed)

		key, ok, err := keys.Key(t.Context(), "other")
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "sk-other", key)
	})

	t.Run("forgets a key removed", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))

		removed, err := keys.Remove(t.Context(), "claude")

		require.NoError(t, err)
		assert.True(t, removed)
		key, ok, err := keys.Key(t.Context(), "claude")
		require.NoError(t, err)
		assert.False(t, ok)
		assert.Empty(t, key)
		again, err := keys.Remove(t.Context(), "claude")
		require.NoError(t, err)
		assert.False(t, again)
	})

	t.Run("removes nothing for a provider without a key", func(t *testing.T) {
		removed, err := open(t).Remove(t.Context(), "claude")

		require.NoError(t, err)
		assert.False(t, removed)
	})

	t.Run("keeps a key again once removed", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-first"))
		_, err := keys.Remove(t.Context(), "claude")
		require.NoError(t, err)

		require.NoError(t, keys.Set(t.Context(), "claude", "sk-second"))

		key, ok, err := keys.Key(t.Context(), "claude")
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "sk-second", key)
	})

	t.Run("takes the longest key", func(t *testing.T) {
		keys := open(t)
		long := strings.Repeat("x", secret.MaxKeySize)
		require.NoError(t, keys.Set(t.Context(), "claude", long))

		key, ok, err := keys.Key(t.Context(), "claude")

		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, long, key)
	})

	t.Run("refuses a name that cannot name a provider", func(t *testing.T) {
		keys := open(t)
		for _, name := range []string{"", "..", "../claude", "a/b", ".claude", "Claude"} {
			require.ErrorIs(t, keys.Set(t.Context(), name, "sk-example"), secret.ErrInvalidProvider, "%q", name)
			_, _, err := keys.Key(t.Context(), name)
			require.ErrorIs(t, err, secret.ErrInvalidProvider, "%q", name)
			_, err = keys.Remove(t.Context(), name)
			require.ErrorIs(t, err, secret.ErrInvalidProvider, "%q", name)
		}
	})

	t.Run("refuses an empty key and keeps the one before", func(t *testing.T) {
		keys := open(t)
		require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))

		err := keys.Set(t.Context(), "claude", "")

		require.ErrorIs(t, err, secret.ErrEmptyKey)
		key, ok, err := keys.Key(t.Context(), "claude")
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "sk-example", key)
	})

	t.Run("refuses what is no key and keeps nothing of it", func(t *testing.T) {
		keys := open(t)
		for _, key := range []string{"sk example", "sk-example\n", strings.Repeat("x", secret.MaxKeySize+1)} {
			require.ErrorIs(t, keys.Set(t.Context(), "claude", key), secret.ErrInvalidKey)
		}

		_, ok, err := keys.Key(t.Context(), "claude")

		require.NoError(t, err)
		assert.False(t, ok)
	})

	t.Run("gives a reader racing writers a whole key", func(t *testing.T) {
		keys := open(t)
		written := []string{"sk-" + strings.Repeat("a", 200), "sk-" + strings.Repeat("b", 100)}
		require.NoError(t, keys.Set(t.Context(), "claude", written[0]))
		const rounds = 20
		var wg sync.WaitGroup
		errs := make(chan error, 2*rounds)
		read := make(chan string, rounds)
		for i := range rounds {
			wg.Go(func() { errs <- keys.Set(t.Context(), "claude", written[i%2]) })
			wg.Go(func() {
				key, _, err := keys.Key(t.Context(), "claude")
				errs <- err
				read <- key
			})
		}
		wg.Wait()
		close(errs)
		close(read)

		for err := range errs {
			require.NoError(t, err)
		}
		for key := range read {
			assert.Contains(t, written, key)
		}
	})
}

// RunSealer runs the contract against the Sealer open returns, each one new.
func RunSealer(t *testing.T, open func(t *testing.T) secret.Sealer) {
	t.Helper()
	plaintext := []byte(`{"key":"sk-example-0123456789"}`)

	t.Run("opens what it sealed with the same additional data", func(t *testing.T) {
		s := open(t)
		sealed, err := s.Seal(t.Context(), plaintext, []byte("person:3"))
		require.NoError(t, err)

		opened, err := s.Open(t.Context(), sealed, []byte("person:3"))

		require.NoError(t, err)
		assert.Equal(t, plaintext, opened)
	})

	t.Run("keeps nothing of the plaintext in clear", func(t *testing.T) {
		sealed, err := open(t).Seal(t.Context(), plaintext, []byte("person:3"))

		require.NoError(t, err)
		assert.False(t, bytes.Contains(sealed, []byte("sk-example")))
	})

	t.Run("seals the same plaintext anew each time", func(t *testing.T) {
		s := open(t)
		first, err := s.Seal(t.Context(), plaintext, []byte("person:3"))
		require.NoError(t, err)

		second, err := s.Seal(t.Context(), plaintext, []byte("person:3"))

		require.NoError(t, err)
		assert.NotEqual(t, first, second)
	})

	t.Run("opens nothing bound to other additional data", func(t *testing.T) {
		s := open(t)
		sealed, err := s.Seal(t.Context(), plaintext, []byte("person:3"))
		require.NoError(t, err)

		for _, other := range [][]byte{[]byte("person:4"), []byte("person:30"), nil} {
			opened, err := s.Open(t.Context(), sealed, other)

			require.ErrorIs(t, err, secret.ErrUnsealable, "%q", other)
			assert.Nil(t, opened)
		}
	})

	t.Run("opens nothing damaged", func(t *testing.T) {
		s := open(t)
		sealed, err := s.Seal(t.Context(), plaintext, []byte("person:3"))
		require.NoError(t, err)

		for name, damaged := range map[string][]byte{
			"a byte changed": append(append([]byte{}, sealed[:len(sealed)-1]...), sealed[len(sealed)-1]^1),
			"cut short":      sealed[:len(sealed)/2],
			"empty":          {},
		} {
			_, err := s.Open(t.Context(), damaged, []byte("person:3"))

			require.ErrorIs(t, err, secret.ErrUnsealable, name)
		}
	})

	t.Run("seals and opens at once", func(t *testing.T) {
		s := open(t)
		const rounds = 20
		var wg sync.WaitGroup
		errs := make(chan error, rounds)
		for range rounds {
			wg.Go(func() {
				sealed, err := s.Seal(t.Context(), plaintext, []byte("person:3"))
				if err == nil {
					_, err = s.Open(t.Context(), sealed, []byte("person:3"))
				}
				errs <- err
			})
		}
		wg.Wait()
		close(errs)

		for err := range errs {
			require.NoError(t, err)
		}
	})
}
