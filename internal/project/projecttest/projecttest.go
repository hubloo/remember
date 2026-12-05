// Package projecttest is the contract suite of project.Repositories, which every implementation
// runs against real repositories in temporary folders, and the git the tests of the project run.
package projecttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/pkg/kit/config"
)

// Run runs the contract of project.Repositories on the implementations newRepositories gives.
// Their git must leave out the configuration of the user and of the system, as Environ does.
func Run(t *testing.T, newRepositories func(t *testing.T) project.Repositories) {
	t.Helper()
	runRemotes(t, newRepositories)
	runTop(t, newRepositories)
}

func runRemotes(t *testing.T, newRepositories func(t *testing.T) project.Repositories) {
	t.Helper()
	t.Run("a folder in no repository has no remote", func(t *testing.T) {
		t.Parallel()
		remotes, err := newRepositories(t).Remotes(t.Context(), t.TempDir(), "")
		require.NoError(t, err)
		assert.Empty(t, remotes)
	})

	t.Run("a repository without a remote has none", func(t *testing.T) {
		t.Parallel()
		remotes, err := newRepositories(t).Remotes(t.Context(), Repository(t), "")
		require.NoError(t, err)
		assert.Empty(t, remotes)
	})

	t.Run("every remote, with the URL it fetches from", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		Exec(t, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
		Exec(t, dir, "remote", "add", "upstream", "git@github.com:kubernetes/kubernetes.git")
		Exec(t, dir, "remote", "set-url", "--push", "origin", "git@github.com:golang/go.git")
		Exec(t, dir, "remote", "add", "local", "/srv/git/notes.git")

		remotes, err := newRepositories(t).Remotes(t.Context(), dir, "")
		require.NoError(t, err)
		assert.ElementsMatch(t, []project.Remote{
			{Name: "origin", URL: "https://github.com/golang/go.git"},
			{Name: "upstream", URL: "git@github.com:kubernetes/kubernetes.git"},
			{Name: "local", URL: "/srv/git/notes.git"},
		}, remotes)
	})

	t.Run("the remotes of a repository from a subfolder and a linked worktree", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		Exec(t, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
		sub := filepath.Join(dir, "src", "cmd")
		require.NoError(t, os.MkdirAll(sub, 0o750))
		worktree := filepath.Join(t.TempDir(), "go-feature")
		Exec(t, dir, "worktree", "add", "--quiet", "--detach", worktree)
		want := []project.Remote{{Name: "origin", URL: "https://github.com/golang/go.git"}}

		r := newRepositories(t)
		for _, from := range []string{sub, worktree, filepath.Join(dir, ".git")} {
			remotes, err := r.Remotes(t.Context(), from, "")
			require.NoError(t, err, from)
			assert.Equal(t, want, remotes, from)
		}
	})

	t.Run("a URL rewritten by the configuration of the repository", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		Exec(t, dir, "config", "url.https://github.com/.insteadOf", "gh:")
		Exec(t, dir, "remote", "add", "origin", "gh:golang/go")

		remotes, err := newRepositories(t).Remotes(t.Context(), dir, "")
		require.NoError(t, err)
		assert.Equal(t, []project.Remote{{Name: "origin", URL: "https://github.com/golang/go"}}, remotes)
	})

	t.Run("the remote of a partial clone", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		Exec(t, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
		Exec(t, dir, "config", "remote.origin.promisor", "true")
		Exec(t, dir, "config", "remote.origin.partialclonefilter", "blob:none")

		remotes, err := newRepositories(t).Remotes(t.Context(), dir, "")
		require.NoError(t, err)
		assert.Equal(t, []project.Remote{{Name: "origin", URL: "https://github.com/golang/go.git"}}, remotes)
	})

	t.Run("a repository git cannot read is an error", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		Write(t, filepath.Join(dir, ".git", "config"), "[core\n")

		_, err := newRepositories(t).Remotes(t.Context(), dir, "")
		require.Error(t, err)
		_, err = newRepositories(t).Top(t.Context(), dir, "")
		require.Error(t, err)
	})

	t.Run("a folder under the ceiling is in no repository of the ceiling", func(t *testing.T) {
		t.Parallel()
		home := Repository(t)
		Exec(t, home, "remote", "add", "origin", "https://github.com/kubernetes/kubernetes.git")
		recipes := filepath.Join(home, "Documents", "Recipes")
		require.NoError(t, os.MkdirAll(recipes, 0o750))
		code := Init(t, filepath.Join(home, "code", "go"))
		Exec(t, code, "remote", "add", "origin", "https://github.com/golang/go.git")
		src := filepath.Join(code, "src")
		require.NoError(t, os.Mkdir(src, 0o750))
		r := newRepositories(t)

		remotes, err := r.Remotes(t.Context(), recipes, home)
		require.NoError(t, err)
		assert.Empty(t, remotes)
		remotes, err = r.Remotes(t.Context(), recipes, "")
		require.NoError(t, err)
		assert.Equal(t, []project.Remote{{Name: "origin", URL: "https://github.com/kubernetes/kubernetes.git"}}, remotes, "no ceiling")
		remotes, err = r.Remotes(t.Context(), src, home)
		require.NoError(t, err)
		assert.Equal(t, []project.Remote{{Name: "origin", URL: "https://github.com/golang/go.git"}}, remotes, "a repository of its own")
	})
}

func runTop(t *testing.T, newRepositories func(t *testing.T) project.Repositories) {
	t.Helper()
	t.Run("the top of the main working tree, from it, a subfolder, a linked worktree and the git directory", func(t *testing.T) {
		t.Parallel()
		dir := Repository(t)
		sub := filepath.Join(dir, "src", "cmd")
		require.NoError(t, os.MkdirAll(sub, 0o750))
		worktree := filepath.Join(t.TempDir(), "notes-feature")
		Exec(t, dir, "worktree", "add", "--quiet", "--detach", worktree)
		worktreeSub := filepath.Join(worktree, "src")
		require.NoError(t, os.Mkdir(worktreeSub, 0o750))

		r := newRepositories(t)
		for _, from := range []string{dir, sub, worktree, worktreeSub, filepath.Join(dir, ".git")} {
			top, err := r.Top(t.Context(), from, "")
			require.NoError(t, err, from)
			SameFolder(t, dir, top, from)
		}
	})

	t.Run("a folder in no repository has no top", func(t *testing.T) {
		t.Parallel()
		top, err := newRepositories(t).Top(t.Context(), t.TempDir(), "")
		require.NoError(t, err)
		assert.Empty(t, top)
	})

	t.Run("a bare repository and its worktrees have no top", func(t *testing.T) {
		t.Parallel()
		bare := filepath.Join(t.TempDir(), "notes.git")
		Exec(t, t.TempDir(), "clone", "--quiet", "--bare", Repository(t), bare)
		worktree := filepath.Join(t.TempDir(), "notes")
		Exec(t, bare, "worktree", "add", "--quiet", "--detach", worktree)

		r := newRepositories(t)
		for _, from := range []string{bare, worktree} {
			top, err := r.Top(t.Context(), from, "")
			require.NoError(t, err, from)
			assert.Empty(t, top, from)
		}
	})

	t.Run("a git directory apart from its working tree, and a submodule", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		notes := filepath.Join(root, "notes")
		Exec(t, root, "init", "--quiet", "--separate-git-dir", filepath.Join(t.TempDir(), "notes.git"), notes)
		sub := filepath.Join(notes, "src")
		require.NoError(t, os.Mkdir(sub, 0o750))
		super := Repository(t)
		Exec(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "--quiet", Repository(t), "lib")
		lib := filepath.Join(super, "lib", "src")
		require.NoError(t, os.Mkdir(lib, 0o750))

		r := newRepositories(t)
		top, err := r.Top(t.Context(), sub, "")
		require.NoError(t, err)
		SameFolder(t, notes, top, "a git directory apart")
		top, err = r.Top(t.Context(), lib, "")
		require.NoError(t, err)
		SameFolder(t, filepath.Join(super, "lib"), top, "a submodule")
	})

	t.Run("a folder under the ceiling has no top in the ceiling", func(t *testing.T) {
		t.Parallel()
		home := Repository(t)
		recipes := filepath.Join(home, "Documents", "Recipes")
		require.NoError(t, os.MkdirAll(recipes, 0o750))
		code := Init(t, filepath.Join(home, "code", "notes"))
		src := filepath.Join(code, "src")
		require.NoError(t, os.Mkdir(src, 0o750))
		r := newRepositories(t)

		top, err := r.Top(t.Context(), recipes, home)
		require.NoError(t, err)
		assert.Empty(t, top)
		top, err = r.Top(t.Context(), recipes, "")
		require.NoError(t, err)
		SameFolder(t, home, top, "no ceiling")
		top, err = r.Top(t.Context(), src, home)
		require.NoError(t, err)
		SameFolder(t, code, top, "a repository of its own")
	})
}

// SameFolder asserts that got is an absolute path to the folder want, through its symbolic links.
func SameFolder(t testing.TB, want, got string, msgAndArgs ...any) {
	t.Helper()
	require.True(t, filepath.IsAbs(got), msgAndArgs...)
	wantInfo, err := os.Stat(want)
	require.NoError(t, err, msgAndArgs...)
	gotInfo, err := os.Stat(got)
	require.NoError(t, err, msgAndArgs...)
	assert.True(t, os.SameFile(wantInfo, gotInfo), msgAndArgs...)
}

// Environ is the environment of the git of a test: that of the process without the variables of
// git of whoever runs the tests (git rebase --exec sets GIT_DIR, which would lead the test to
// their repository), and without the configuration of the user and of the system, which may
// rewrite the URLs of remotes.
func Environ() []string {
	return append(
		slices.DeleteFunc(config.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") }),
		"LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	)
}

// Exec runs git in dir, in Environ, and returns what it printed, without the spaces around it.
func Exec(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // git, in the folders of a test
	cmd.Dir = dir
	cmd.Env = Environ()
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %s: %s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

// Repository makes a repository with one commit in a temporary folder, and returns its folder.
func Repository(t testing.TB) string {
	t.Helper()
	return Init(t, t.TempDir())
}

// Init makes dir, and its parents, a repository with one commit, and returns it.
func Init(t testing.TB, dir string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o750))
	Exec(t, dir, "init", "--quiet", "--initial-branch", "main")
	Exec(t, dir, "-c", "user.name=Remember", "-c", "user.email=remember@example.com",
		"commit", "--quiet", "--allow-empty", "--no-gpg-sign", "--message", "first")
	return dir
}

// Write writes a file, its folder made first.
func Write(t testing.TB, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}
