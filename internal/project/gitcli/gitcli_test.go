package gitcli_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/project/gitcli"
	"github.com/hubloo/remember/internal/project/projecttest"
)

func TestContract(t *testing.T) {
	t.Parallel()
	projecttest.Run(t, func(*testing.T) project.Repositories {
		return gitcli.NewWith(gitcli.Options{Environ: projecttest.Environ()})
	})
}

// The variables of git of the shell a hook runs in never lead it to another repository or another
// configuration: it reads the folder it is given alone.
func TestTheVariablesOfTheCallerNeverRedirectGit(t *testing.T) {
	caller := projecttest.Repository(t)
	projecttest.Exec(t, caller, "remote", "add", "origin", "https://github.com/kubernetes/kubernetes.git")
	dir := projecttest.Repository(t)
	projecttest.Exec(t, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
	sub := filepath.Join(dir, "src")
	projecttest.Write(t, filepath.Join(sub, "go.mod"), "module std\n")
	variables := map[string]string{
		"GIT_DIR":                 filepath.Join(caller, ".git"),
		"GIT_WORK_TREE":           caller,
		"GIT_CEILING_DIRECTORIES": dir,
		"GIT_CONFIG_COUNT":        "1",
		"GIT_CONFIG_KEY_0":        "url.https://example.com/.insteadOf",
		"GIT_CONFIG_VALUE_0":      "https://github.com/",
		"GIT_CONFIG_PARAMETERS":   "'url.https://example.com/.insteadof'='https://github.com/'",
		"LC_ALL":                  "fr_FR.UTF-8",
		// The configuration of whoever runs the tests, which may rewrite URLs, left out.
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
	}
	environ := projecttest.Environ()
	for name, value := range variables {
		t.Setenv(name, value)
		environ = append(environ, name+"="+value)
	}

	for name, r := range map[string]project.Repositories{
		"its own environment":         gitcli.NewWith(gitcli.Options{Environ: environ}),
		"the environment of the hook": gitcli.New(),
	} {
		remotes, err := r.Remotes(t.Context(), sub, "")
		require.NoError(t, err, name)
		assert.Equal(t, []project.Remote{{Name: "origin", URL: "https://github.com/golang/go.git"}}, remotes, name)
		top, err := r.Top(t.Context(), sub, "")
		require.NoError(t, err, name)
		projecttest.SameFolder(t, dir, top, name)

		remotes, err = r.Remotes(t.Context(), t.TempDir(), "")
		require.NoError(t, err, "%s: a folder in no repository, whatever the language", name)
		assert.Empty(t, remotes, name)
		top, err = r.Top(t.Context(), t.TempDir(), "")
		require.NoError(t, err, name)
		assert.Empty(t, top, name)
	}
}

func TestAFolderThatIsGoneIsAnError(t *testing.T) {
	t.Parallel()
	r := gitcli.NewWith(gitcli.Options{Environ: projecttest.Environ()})
	_, err := r.Remotes(t.Context(), filepath.Join(t.TempDir(), "gone"), "")
	require.Error(t, err)
	_, err = r.Top(t.Context(), filepath.Join(t.TempDir(), "gone"), "")
	require.Error(t, err)
}

func TestAGitThatCannotRunIsAnError(t *testing.T) {
	t.Parallel()
	r := gitcli.NewWith(gitcli.Options{Binary: filepath.Join(t.TempDir(), "git")})
	_, err := r.Remotes(t.Context(), t.TempDir(), "")
	require.Error(t, err)
}

// fakeGit returns a git that runs script, a shell script given the arguments of git.
func fakeGit(t *testing.T, script string) project.Repositories {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "git")
	projecttest.Write(t, binary, "#!/bin/sh\n"+script)
	require.NoError(t, os.Chmod(binary, 0o700))
	return gitcli.NewWith(gitcli.Options{Binary: binary, Environ: projecttest.Environ()})
}

func TestATopGitDoesNotTellIsAnError(t *testing.T) {
	t.Parallel()
	_, err := fakeGit(t, "printf 'true\\n'\n").Top(t.Context(), t.TempDir(), "")
	require.Error(t, err, "fewer lines than asked")

	r := fakeGit(t, `case "$*" in
*--show-toplevel*) echo "fatal: no working tree" >&2; exit 128 ;;
*) printf 'true\n/srv/notes.git\n/srv/notes.git\n' ;;
esac
`)
	_, err = r.Top(t.Context(), t.TempDir(), "")
	require.ErrorContains(t, err, "no working tree")
}

func TestAGitStoppedByItsContextSaysWhy(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := gitcli.NewWith(gitcli.Options{Environ: projecttest.Environ()})
	_, err := r.Remotes(ctx, projecttest.Repository(t), "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestTheFailureOfGitSaysWhatGitSaid(t *testing.T) {
	t.Parallel()
	dir := projecttest.Repository(t)
	projecttest.Write(t, filepath.Join(dir, ".git", "config"), "[core\n")
	r := gitcli.NewWith(gitcli.Options{Environ: projecttest.Environ()})
	_, err := r.Remotes(t.Context(), dir, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "git remote --verbose: exit 128")
	assert.Contains(t, err.Error(), "bad config")
}
