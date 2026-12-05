package file_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
)

func TestModuleProvidesTheKeyStoreOfItsFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	var store keystore.KeyStore
	fxtest.New(t, fx.Supply(file.Config{Dir: dir}), file.Module, fx.Populate(&store)).RequireStart().RequireStop()

	_, err := store.PublicKey(t.Context())

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, file.KeyFile))
}
