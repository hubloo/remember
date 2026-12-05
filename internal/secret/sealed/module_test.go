package sealed_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/sealed"
)

func TestModuleMakesTheKeyOfTheServerAsItStarts(t *testing.T) {
	p := paths(t)
	app := fxtest.New(t, fx.Supply(p), sealed.Module)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	info, err := os.Stat(p.Key)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestModuleSweepsWhatAMakingOfTheKeyOfTheServerLeft(t *testing.T) {
	p := paths(t)
	leftover := filepath.Join(filepath.Dir(p.Key), ".key-123")
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Key), 0o700))
	require.NoError(t, os.WriteFile(leftover, make([]byte, 32), 0o600))
	app := fxtest.New(t, fx.Supply(p), sealed.Module)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	assert.NoFileExists(t, leftover)
	assert.FileExists(t, p.Key)
}

func TestModuleStopsTheStartWhenItCannotSweep(t *testing.T) {
	skipAsRoot(t)
	p := paths(t)
	dir := filepath.Dir(p.Key)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".key-123"), make([]byte, 32), 0o600))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	app := fx.New(fx.NopLogger, fx.Supply(p), sealed.Module)

	err := app.Start(t.Context())

	require.ErrorContains(t, err, "remove what a making of the key of the server left")
}

func TestModuleProvidesTheKeysAndTheReaderOfTheModel(t *testing.T) {
	var keys secret.Keys
	var reader secret.Reader
	app := fxtest.New(t, fx.Supply(paths(t)), sealed.Module, fx.Populate(&keys, &reader))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))

	key, ok, err := reader.Key(t.Context(), "claude")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "sk-example", key)
}

func TestModuleStopsTheStartOnAnExposedKeyOfTheServer(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(p.Secrets, 0o700))
	require.NoError(t, os.WriteFile(p.Key, make([]byte, 32), 0o644))
	require.NoError(t, os.Chmod(p.Key, 0o644))
	app := fx.New(fx.NopLogger, fx.Supply(p), sealed.Module)

	err := app.Start(t.Context())

	require.ErrorIs(t, err, secret.ErrServerKeyExposed)
}

func TestModuleRefusesPathsThatAreNotAbsolute(t *testing.T) {
	app := fx.New(fx.NopLogger, fx.Supply(sealed.Paths{Key: "key", Secrets: "secrets"}), sealed.Module)

	require.Error(t, app.Err())
}
