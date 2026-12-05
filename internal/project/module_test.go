package project_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/project/gitcli"
)

func TestTheModuleIdentifiesForThePersonOfTheProcess(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// The configuration of whoever runs the tests, which may rewrite URLs, left out.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(home, "notes")
	require.NoError(t, os.Mkdir(dir, 0o750))
	var identifier project.Identifier
	fxtest.New(t, project.Module, gitcli.Module, fx.Populate(&identifier)).RequireStart().RequireStop()

	got, err := identifier.Identify(t.Context(), home)
	require.NoError(t, err)
	assert.True(t, got.IsZero(), "the home folder")

	got, err = identifier.Identify(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, project.Project{Key: "folder:notes", Name: "notes"}, got)
}

func TestTheModuleNeedsAHomeFolder(t *testing.T) {
	t.Setenv("HOME", "")
	app := fx.New(project.Module, gitcli.Module, fx.Invoke(func(project.Identifier) {}), fx.NopLogger)

	require.Error(t, app.Err())
}
