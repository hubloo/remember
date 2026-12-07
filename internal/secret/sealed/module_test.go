package sealed_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/sealed"
)

func TestModuleMakesTheKeyOfTheServerAsItStarts(t *testing.T) {
	p := paths(t)
	app := fxtest.New(t, fx.Supply(p, zerolog.Nop()), sealed.Module)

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
	app := fxtest.New(t, fx.Supply(p, zerolog.Nop()), sealed.Module)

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
	app := fx.New(fx.NopLogger, fx.Supply(p, zerolog.Nop()), sealed.Module)

	err := app.Start(t.Context())

	require.ErrorContains(t, err, "remove what a making of the key of the server left")
}

func TestModuleProvidesTheKeysAndTheReaderOfTheModel(t *testing.T) {
	var keys secret.Keys
	var reader secret.Reader
	app := fxtest.New(t, fx.Supply(paths(t), zerolog.Nop()), sealed.Module, fx.Populate(&keys, &reader))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	require.NoError(t, keys.Set(t.Context(), "claude", "sk-example"))

	key, ok, err := reader.Key(t.Context(), "claude")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "sk-example", key)
}

func TestModuleProvidesTheSealerUnderTheKeyOfTheKeys(t *testing.T) {
	p := paths(t)
	var s secret.Sealer
	app := fxtest.New(t, fx.Supply(p, zerolog.Nop()), sealed.Module, fx.Populate(&s))
	app.RequireStart()
	t.Cleanup(app.RequireStop)

	sealedData, err := s.Seal(t.Context(), []byte("sk-example"), []byte("person:3"))
	require.NoError(t, err)

	opened, err := sealer(t, p).Open(t.Context(), sealedData, []byte("person:3"))
	require.NoError(t, err)
	assert.Equal(t, []byte("sk-example"), opened)
}

func TestModuleStopsTheStartOnAnExposedKeyOfTheServer(t *testing.T) {
	p := paths(t)
	require.NoError(t, os.MkdirAll(p.Secrets, 0o700))
	require.NoError(t, os.WriteFile(p.Key, make([]byte, 32), 0o644))
	require.NoError(t, os.Chmod(p.Key, 0o644))
	app := fx.New(fx.NopLogger, fx.Supply(p, zerolog.Nop()), sealed.Module)

	err := app.Start(t.Context())

	require.ErrorIs(t, err, secret.ErrServerKeyExposed)
}

func TestModuleRefusesPathsThatAreNotAbsolute(t *testing.T) {
	app := fx.New(fx.NopLogger, fx.Supply(sealed.Paths{Key: "key", Secrets: "secrets"}, zerolog.Nop()), sealed.Module)

	require.Error(t, app.Err())
}

func TestModuleWarnsWhenItMakesAKeyOfTheServerWhileKeysAreSealed(t *testing.T) {
	p := paths(t)
	require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))
	require.NoError(t, open(t, p).Set(t.Context(), "other", "sk-other"))
	require.NoError(t, os.Remove(p.Key))
	var logs bytes.Buffer
	app := fxtest.New(t, fx.Supply(p, zerolog.New(&logs)), sealed.Module)

	app.RequireStart()
	t.Cleanup(app.RequireStop)

	assert.Contains(t, logs.String(), `"level":"warn"`)
	assert.Contains(t, logs.String(), `"sealed":2`)
	assert.Contains(t, logs.String(), "restore the key of the server")
	assert.NotContains(t, logs.String(), "sk-")
}

func TestModuleWarnsOfNothingWhenTheKeysStillOpen(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, p sealed.Paths){
		"no key sealed yet": func(*testing.T, sealed.Paths) {},
		"keys sealed under the key kept": func(t *testing.T, p sealed.Paths) {
			require.NoError(t, open(t, p).Set(t.Context(), "claude", "sk-example"))
		},
		"what a key set left, without a key": func(t *testing.T, p sealed.Paths) {
			require.NoError(t, os.MkdirAll(p.Secrets, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(p.Secrets, ".claude-123"), []byte("left"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := paths(t)
			prepare(t, p)
			var logs bytes.Buffer
			app := fxtest.New(t, fx.Supply(p, zerolog.New(&logs)), sealed.Module)

			app.RequireStart()
			t.Cleanup(app.RequireStop)

			assert.Empty(t, logs.String())
		})
	}
}

func TestModuleStopsTheStartWhenItCannotCountTheSealedKeys(t *testing.T) {
	skipAsRoot(t)
	p := paths(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(p.Secrets), 0o700))
	require.NoError(t, os.Mkdir(p.Secrets, 0o300))
	t.Cleanup(func() { _ = os.Chmod(p.Secrets, 0o700) })
	app := fx.New(fx.NopLogger, fx.Supply(p, zerolog.Nop()), sealed.Module)

	err := app.Start(t.Context())

	require.ErrorContains(t, err, "list the keys of the providers")
}
