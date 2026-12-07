package sealed_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/sealed"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

// paths returns the paths of the key of the server and of the sealed keys under a new home.
func paths(t *testing.T) sealed.Paths {
	t.Helper()
	server := filepath.Join(t.TempDir(), "server")
	return sealed.Paths{Key: filepath.Join(server, "key"), Secrets: filepath.Join(server, "secrets")}
}

func open(t *testing.T, p sealed.Paths) secret.Keys {
	t.Helper()
	keys, err := sealed.New(p)
	require.NoError(t, err)
	return keys
}

func TestContract(t *testing.T) {
	secrettest.Run(t, func(t *testing.T) secret.Keys { return open(t, paths(t)) })
}

func TestSealerContract(t *testing.T) {
	secrettest.RunSealer(t, func(t *testing.T) secret.Sealer { return sealer(t, paths(t)) })
}

func sealer(t *testing.T, p sealed.Paths) secret.Sealer {
	t.Helper()
	s, err := sealed.NewSealer(p)
	require.NoError(t, err)
	return s
}

func TestNewSealerRefusesPathsThatAreNotAbsolute(t *testing.T) {
	s, err := sealed.NewSealer(sealed.Paths{Key: "server/key", Secrets: "/home/server/secrets"})

	require.Error(t, err)
	assert.Nil(t, s)
}

func TestASealOutlivesItsProcess(t *testing.T) {
	p := paths(t)
	sealedData, err := sealer(t, p).Seal(t.Context(), []byte("sk-example"), []byte("person:3"))
	require.NoError(t, err)

	opened, err := sealer(t, p).Open(t.Context(), sealedData, []byte("person:3"))

	require.NoError(t, err)
	assert.Equal(t, []byte("sk-example"), opened)
}

func TestASealUnderAnotherKeyOfTheServerDoesNotOpen(t *testing.T) {
	sealedData, err := sealer(t, paths(t)).Seal(t.Context(), []byte("sk-example"), []byte("person:3"))
	require.NoError(t, err)

	_, err = sealer(t, paths(t)).Open(t.Context(), sealedData, []byte("person:3"))

	require.ErrorIs(t, err, secret.ErrUnsealable)
}

func TestTheSealerAndTheKeysOfTheProvidersNeverOpenEachOther(t *testing.T) {
	p := paths(t)
	require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))
	file, err := os.ReadFile(filepath.Join(p.Secrets, "claude"))
	require.NoError(t, err)
	s := sealer(t, p)

	for _, data := range []string{"claude", "remember-provider-key-v1:claude"} {
		_, err := s.Open(t.Context(), file, []byte(data))
		require.ErrorIs(t, err, secret.ErrUnsealable, "the key of a provider opened through the sealer with %q", data)
	}
	sealedData, err := s.Seal(t.Context(), []byte("sk-other"), []byte("claude"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(p.Secrets, "claude"), sealedData, 0o600))
	_, _, err = open(t, p).Key(t.Context(), "claude")
	require.ErrorIs(t, err, secret.ErrUnsealable, "a seal of the sealer opened as the key of a provider")
}

func TestTheSealerRefusesAnExposedKeyOfTheServer(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Key), 0o700))
	require.NoError(t, os.WriteFile(p.Key, make([]byte, 32), 0o600))
	require.NoError(t, os.Chmod(p.Key, 0o644))
	s := sealer(t, p)

	_, sealErr := s.Seal(t.Context(), []byte("sk-example"), nil)
	_, openErr := s.Open(t.Context(), make([]byte, 40), nil)

	require.ErrorIs(t, sealErr, secret.ErrServerKeyExposed)
	require.ErrorIs(t, openErr, secret.ErrServerKeyExposed)
}

func TestNewRefusesPathsThatAreNotAbsolute(t *testing.T) {
	for _, p := range []sealed.Paths{
		{},
		{Key: "server/key", Secrets: "/home/server/secrets"},
		{Key: "/home/server/key", Secrets: "server/secrets"},
	} {
		keys, err := sealed.New(p)

		require.Error(t, err, "%+v", p)
		assert.Nil(t, keys)
	}
}

func TestKeysOutliveTheirProcess(t *testing.T) {
	p := paths(t)
	require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))

	key, ok, err := open(t, p).Key(t.Context(), "claude")

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "sk-example", key)
}

func TestSetSealsTheKeyInAFileOnlyItsOwnerReads(t *testing.T) {
	p := paths(t)
	const key = "sk-example-0123456789"

	require.NoError(t, open(t, p).Set(t.Context(), "claude", key))

	data, err := os.ReadFile(filepath.Join(p.Secrets, "claude"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), key)
	assert.Len(t, data, len(key)+12+16, "a nonce, the sealed key and its tag")
	info, err := os.Stat(filepath.Join(p.Secrets, "claude"))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(p.Secrets)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), dir.Mode().Perm())
	server, err := os.Stat(p.Key)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), server.Mode().Perm())
	assertNoLeftovers(t, p)
}

// skipAsRoot skips a test that counts on a mode to refuse access, which root passes.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root passes the modes this test counts on")
	}
}

// assertNoLeftovers asserts that no temporary file is left next to the keys.
func assertNoLeftovers(t *testing.T, p sealed.Paths) {
	t.Helper()
	for _, dir := range []string{filepath.Dir(p.Key), p.Secrets} {
		leftovers, err := filepath.Glob(filepath.Join(dir, ".*"))
		require.NoError(t, err)
		assert.Empty(t, leftovers, dir)
	}
}

func TestSetSealsTheSameKeyAnewEachTime(t *testing.T) {
	p := paths(t)
	keys := open(t, p)
	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))
	first, err := os.ReadFile(filepath.Join(p.Secrets, "claude"))
	require.NoError(t, err)

	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))

	second, err := os.ReadFile(filepath.Join(p.Secrets, "claude"))
	require.NoError(t, err)
	assert.NotEqual(t, first, second)
}

func TestReadingAndRemovingMakeNothing(t *testing.T) {
	p := paths(t)
	keys := open(t, p)

	_, ok, err := keys.Key(t.Context(), "claude")
	require.NoError(t, err)
	require.False(t, ok)
	removed, err := keys.Remove(t.Context(), "claude")
	require.NoError(t, err)
	require.False(t, removed)

	assert.NoDirExists(t, filepath.Dir(p.Key))
}

func TestAKeyMovedToAnotherProviderDoesNotOpen(t *testing.T) {
	p := paths(t)
	keys := open(t, p)
	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))
	require.NoError(t, os.Rename(filepath.Join(p.Secrets, "claude"), filepath.Join(p.Secrets, "other")))

	_, _, err := keys.Key(t.Context(), "other")

	require.ErrorIs(t, err, secret.ErrUnsealable)
	require.ErrorContains(t, err, "other")
	assert.NotContains(t, err.Error(), "sk-example")
}

func TestAKeySealedUnderAnotherKeyOfTheServerDoesNotOpen(t *testing.T) {
	p := paths(t)
	require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))
	other := make([]byte, 32)
	_, _ = rand.Read(other)
	require.NoError(t, os.WriteFile(p.Key, other, 0o600))

	_, _, err := open(t, p).Key(t.Context(), "claude")

	require.ErrorIs(t, err, secret.ErrUnsealable)
}

func TestADamagedKeyDoesNotOpen(t *testing.T) {
	for name, damage := range map[string]func(data []byte) []byte{
		"a byte flipped": func(data []byte) []byte { data[len(data)/2] ^= 1; return data },
		"emptied":        func([]byte) []byte { return nil },
		"cut short":      func(data []byte) []byte { return data[:10] },
		"its tag cut":    func(data []byte) []byte { return data[:len(data)-1] },
		"grown":          func(data []byte) []byte { return append(data, make([]byte, secret.MaxKeySize)...) },
	} {
		t.Run(name, func(t *testing.T) {
			p := paths(t)
			keys := open(t, p)
			require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))
			path := filepath.Join(p.Secrets, "claude")
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, damage(data), 0o600))

			_, _, err = keys.Key(t.Context(), "claude")

			require.ErrorIs(t, err, secret.ErrUnsealable)
		})
	}
}

func TestKeysRefuseAnExposedKeyOfTheServer(t *testing.T) {
	p := paths(t)
	require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))
	require.NoError(t, os.Chmod(p.Key, 0o644))
	keys := open(t, p)

	_, _, err := keys.Key(t.Context(), "claude")
	require.ErrorIs(t, err, secret.ErrServerKeyExposed)
	err = keys.Set(t.Context(), "other", "sk-other")
	require.ErrorIs(t, err, secret.ErrServerKeyExposed)

	assert.NoFileExists(t, filepath.Join(p.Secrets, "other"))
}

func TestKeysRefuseAKeyOfTheServerOfAnotherSize(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Key), 0o700))
	require.NoError(t, os.WriteFile(p.Key, make([]byte, 16), 0o600))

	err := open(t, p).Set(t.Context(), "claude", "sk-example")

	require.ErrorIs(t, err, secret.ErrInvalidServerKey)
	assert.NoFileExists(t, filepath.Join(p.Secrets, "claude"))
}

func TestKeysRacingToMakeTheKeyOfTheServerAgreeOnIt(t *testing.T) {
	p := paths(t)
	const writers = 8
	instances := make([]secret.Keys, writers)
	for i := range writers {
		instances[i] = open(t, p)
	}
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i, keys := range instances {
		wg.Go(func() { errs[i] = keys.Set(t.Context(), fmt.Sprint("provider-", i), fmt.Sprint("sk-", i)) })
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs...))

	keys := open(t, p)
	for i := range writers {
		key, ok, err := keys.Key(t.Context(), fmt.Sprint("provider-", i))
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, fmt.Sprint("sk-", i), key)
	}
}

func TestSetFailsWhenTheFolderOfTheKeysCannotBeMade(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Secrets), 0o700))
	require.NoError(t, os.WriteFile(p.Secrets, nil, 0o600))

	err := open(t, p).Set(t.Context(), "claude", "sk-example")

	require.ErrorContains(t, err, "make the folder")
}

func TestSetFailsWhenTheFolderOfTheKeysIsReadOnly(t *testing.T) {
	skipAsRoot(t)
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Secrets), 0o700))
	require.NoError(t, os.Mkdir(p.Secrets, 0o500))
	t.Cleanup(func() { _ = os.Chmod(p.Secrets, 0o700) })

	err := open(t, p).Set(t.Context(), "claude", "sk-example")

	require.ErrorContains(t, err, "seal the key of the provider claude")
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestSetFailsWhenTheKeyCannotTakeItsPlace(t *testing.T) {
	p := paths(t)
	blocking := filepath.Join(p.Secrets, "claude")
	require.NoError(t, os.MkdirAll(filepath.Join(blocking, "inside"), 0o700))

	err := open(t, p).Set(t.Context(), "claude", "sk-example")

	require.ErrorContains(t, err, "store the key of the provider claude")
	assertNoLeftovers(t, p)
}

func TestKeyFailsWhenTheKeyCannotBeRead(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Join(p.Secrets, "claude"), 0o700))

	_, _, err := open(t, p).Key(t.Context(), "claude")

	require.ErrorContains(t, err, "read the key of the provider claude")
	require.NotErrorIs(t, err, secret.ErrUnsealable)
}

func TestKeyFailsWhenTheKeyCannotBeOpened(t *testing.T) {
	skipAsRoot(t)
	p := paths(t)
	keys := open(t, p)
	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))
	require.NoError(t, os.Chmod(filepath.Join(p.Secrets, "claude"), 0o200))

	_, _, err := keys.Key(t.Context(), "claude")

	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestKeyFailsWhenTheKeyOfTheServerCannotBeMade(t *testing.T) {
	skipAsRoot(t)
	p := paths(t)
	require.NoError(t, os.MkdirAll(p.Secrets, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(p.Secrets, "claude"), []byte(strings.Repeat("x", 40)), 0o600))
	require.NoError(t, os.Chmod(filepath.Dir(p.Key), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(p.Key), 0o700) })

	_, _, err := open(t, p).Key(t.Context(), "claude")

	require.ErrorContains(t, err, "write the key of the server")
}

func TestRemoveFailsWhenTheKeyCannotBeRemoved(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Join(p.Secrets, "claude", "inside"), 0o700))

	_, err := open(t, p).Remove(t.Context(), "claude")

	require.ErrorContains(t, err, "remove the key of the provider claude")
}
