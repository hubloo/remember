package sealed

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
)

func TestLoadServerKeyMakesAKeyOnlyItsOwnerReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server", "key")

	key, made, err := loadServerKey(path)

	require.NoError(t, err)
	assert.True(t, made)
	assert.Len(t, key, serverKeySize)
	assert.NotEqual(t, make([]byte, serverKeySize), key)
	stored, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, key, stored)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), dir.Mode().Perm())
	assertNoLeftovers(t, filepath.Dir(path))
}

// skipAsRoot skips a test that counts on a mode to refuse access, which root passes.
func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root passes the modes this test counts on")
	}
}

// assertNoLeftovers asserts that no temporary file is left in dir.
func assertNoLeftovers(t *testing.T, dir string) {
	t.Helper()
	leftovers, err := filepath.Glob(filepath.Join(dir, ".*"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}

func TestLoadServerKeyReadsTheKeyMadeBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	first, _, err := loadServerKey(path)
	require.NoError(t, err)

	second, made, err := loadServerKey(path)

	require.NoError(t, err)
	assert.False(t, made)
	assert.Equal(t, first, second)
}

func TestLoadServerKeyTakesAKeyItsOwnerCannotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	first, _, err := loadServerKey(path)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(path, 0o400))

	second, _, err := loadServerKey(path)

	require.NoError(t, err)
	assert.Equal(t, first, second)
}

func TestLoadersRacingToMakeTheKeyAgreeOnIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server", "key")
	const loaders = 16
	keys := make([][]byte, loaders)
	made := make([]bool, loaders)
	errs := make([]error, loaders)
	var wg sync.WaitGroup
	for i := range loaders {
		wg.Go(func() { keys[i], made[i], errs[i] = loadServerKey(path) })
	}
	wg.Wait()

	require.NoError(t, errors.Join(errs...))
	for _, key := range keys[1:] {
		assert.Equal(t, keys[0], key)
	}
	makers := 0
	for _, m := range made {
		if m {
			makers++
		}
	}
	assert.Equal(t, 1, makers, "one loader made the key")
	assertNoLeftovers(t, filepath.Dir(path))
}

func TestLoadServerKeyRefusesAKeyOpenToOthers(t *testing.T) {
	for _, mode := range []fs.FileMode{0o640, 0o604, 0o660, 0o644, 0o606, 0o610} {
		path := filepath.Join(t.TempDir(), "key")
		_, _, err := loadServerKey(path)
		require.NoError(t, err)
		require.NoError(t, os.Chmod(path, mode))

		_, _, err = loadServerKey(path)

		require.ErrorIs(t, err, secret.ErrServerKeyExposed, "%04o", mode)
		assert.ErrorContains(t, err, path)
	}
}

func TestLoadServerKeyRefusesAKeyOfAnotherSize(t *testing.T) {
	for _, size := range []int{0, 16, serverKeySize - 1, serverKeySize + 1, 64} {
		path := filepath.Join(t.TempDir(), "key")
		require.NoError(t, os.WriteFile(path, make([]byte, size), 0o600))

		_, _, err := loadServerKey(path)

		require.ErrorIs(t, err, secret.ErrInvalidServerKey, "%d bytes", size)
		assert.ErrorContains(t, err, path)
	}
}

func TestLoadServerKeyLeavesWhatTheFileHoldsOutOfItsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(path, []byte("sk-example-not-a-key-of-the-server"), 0o600))

	_, _, err := loadServerKey(path)

	require.ErrorIs(t, err, secret.ErrInvalidServerKey)
	assert.NotContains(t, err.Error(), "sk-example")
}

func TestLoadServerKeyRefusesAFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.Mkdir(path, 0o700))

	_, _, err := loadServerKey(path)

	require.ErrorIs(t, err, secret.ErrInvalidServerKey)
}

func TestLoadServerKeyFailsWhenTheKeyIsUnreadable(t *testing.T) {
	skipAsRoot(t)
	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(path, make([]byte, serverKeySize), 0o200))

	_, _, err := loadServerKey(path)

	require.ErrorContains(t, err, "open the key of the server")
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestLoadServerKeyFailsWhenItsFolderCannotBeMade(t *testing.T) {
	skipAsRoot(t)
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.Mkdir(home, 0o500))
	t.Cleanup(func() { _ = os.Chmod(home, 0o700) })

	_, _, err := loadServerKey(filepath.Join(home, "server", "key"))

	require.ErrorContains(t, err, "make the folder")
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestLoadServerKeyFailsWhenItsPathCrossesAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	_, _, err := loadServerKey(filepath.Join(file, "server", "key"))

	require.ErrorContains(t, err, "open the key of the server")
}

func TestLoadServerKeyFailsWhenItsFolderIsReadOnly(t *testing.T) {
	skipAsRoot(t)
	dir := filepath.Join(t.TempDir(), "server")
	require.NoError(t, os.Mkdir(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, _, err := loadServerKey(filepath.Join(dir, "key"))

	require.ErrorContains(t, err, "write the key of the server")
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestSweepServerKeyRemovesWhatAMakingOfTheKeyLeft(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	path := filepath.Join(dir, "key")
	_, _, err := loadServerKey(path)
	require.NoError(t, err)
	for _, name := range []string{".key-123", ".key-abc", ".other-123", "keys", "secrets"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("left"), 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".key-folder"), 0o700))

	require.NoError(t, sweepServerKey(path))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.ElementsMatch(t, []string{"key", ".key-folder", ".other-123", "keys", "secrets"}, names)
}

func TestSweepServerKeyTakesAFolderNotMadeYet(t *testing.T) {
	require.NoError(t, sweepServerKey(filepath.Join(t.TempDir(), "server", "key")))
}

func TestSweepServerKeyFailsWhenItsFolderCannotBeListed(t *testing.T) {
	skipAsRoot(t)
	dir := filepath.Join(t.TempDir(), "server")
	require.NoError(t, os.Mkdir(dir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := sweepServerKey(filepath.Join(dir, "key"))

	require.ErrorContains(t, err, "list the folder")
}

func TestSweepServerKeyFailsWhenALeftoverCannotBeRemoved(t *testing.T) {
	skipAsRoot(t)
	dir := filepath.Join(t.TempDir(), "server")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".key-123"), []byte("left"), 0o600))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := sweepServerKey(filepath.Join(dir, "key"))

	require.ErrorContains(t, err, "remove what a making of the key of the server left")
}
