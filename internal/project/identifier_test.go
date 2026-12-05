package project_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/project/gitcli"
	"github.com/hubloo/remember/internal/project/mocks"
	"github.com/hubloo/remember/internal/project/projecttest"
)

var (
	golang     = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	kubernetes = project.Project{Key: "github.com/kubernetes/kubernetes", Organization: "github.com/kubernetes", Name: "kubernetes"}
	clientGo   = project.Project{Key: "gitlab.com/gitlab-org/api/client-go", Organization: "gitlab.com/gitlab-org", Name: "client-go"}
	notes      = project.Project{Key: "folder:notes", Name: "notes"}
)

const homeFolder = "/home/user"

func TestIdentifyTakesTheRemoteOfTheRepository(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		remotes []project.Remote
		want    project.Project
	}{
		"origin": {
			remotes: []project.Remote{{Name: "origin", URL: "https://github.com/golang/go.git"}},
			want:    golang,
		},
		"origin before the remotes before it in name order": {
			remotes: []project.Remote{
				{Name: "upstream", URL: "https://github.com/kubernetes/kubernetes.git"},
				{Name: "origin", URL: "git@github.com:golang/go.git"},
				{Name: "fork", URL: "https://gitlab.com/gitlab-org/api/client-go.git"},
			},
			want: golang,
		},
		"without origin, the first remote in name order": {
			remotes: []project.Remote{
				{Name: "upstream", URL: "https://github.com/kubernetes/kubernetes.git"},
				{Name: "fork", URL: "https://gitlab.com/gitlab-org/api/client-go.git"},
			},
			want: clientGo,
		},
		"an origin that names no server gives way to another remote": {
			remotes: []project.Remote{
				{Name: "origin", URL: "/srv/git/go.git"},
				{Name: "backup", URL: "file:///srv/git/go.git"},
				{Name: "upstream", URL: "https://github.com/kubernetes/kubernetes"},
			},
			want: kubernetes,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repositories := mocks.NewRepositories(t)
			repositories.EXPECT().Remotes(t.Context(), "/home/user/work/go", homeFolder).Return(tc.remotes, nil)

			got, err := project.NewIdentifier(repositories, homeFolder+"/").Identify(t.Context(), "/home/user/work/go/")

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestARepositoryWithoutARemoteIsTheTopOfItsMainWorkingTree(t *testing.T) {
	t.Parallel()
	const dir = "/home/user/work/notes-feature/src"
	cases := map[string]struct {
		remotes []project.Remote
		top     string
		want    project.Project
	}{
		"no remote": {top: "/home/user/work/notes", want: notes},
		"no remote that names a server": {
			remotes: []project.Remote{{Name: "origin", URL: "/srv/git/notes.git"}},
			top:     "/home/user/work/notes/",
			want:    notes,
		},
		"no repository, or no main working tree, is the folder of the session": {
			want: project.Project{Key: "folder:src", Name: "src"},
		},
		"a top at the home folder is the folder of the session": {
			top:  homeFolder,
			want: project.Project{Key: "folder:src", Name: "src"},
		},
		"a top at the root is the folder of the session": {
			top:  "/",
			want: project.Project{Key: "folder:src", Name: "src"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repositories := mocks.NewRepositories(t)
			repositories.EXPECT().Remotes(t.Context(), dir, homeFolder).Return(tc.remotes, nil)
			repositories.EXPECT().Top(t.Context(), dir, homeFolder).Return(tc.top, nil)

			got, err := project.NewIdentifier(repositories, homeFolder).Identify(t.Context(), dir)

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestTheHomeFolderAndTheRootAreNoProject(t *testing.T) {
	t.Parallel()
	identifier := project.NewIdentifier(mocks.NewRepositories(t), "/home/user/")
	for _, dir := range []string{"/home/user", "/home/user/", "/home/user/work/..", "/", "/work/.."} {
		got, err := identifier.Identify(t.Context(), dir)

		require.NoError(t, err, dir)
		assert.True(t, got.IsZero(), "%s gives %v", dir, got)
	}
}

func TestAHomeThatIsNoAbsolutePathIsNoCeiling(t *testing.T) {
	t.Parallel()
	for _, home := range []string{"", "home/user"} {
		repositories := mocks.NewRepositories(t)
		repositories.EXPECT().Remotes(t.Context(), "/work/go", "").
			Return([]project.Remote{{Name: "origin", URL: "https://github.com/golang/go"}}, nil)

		got, err := project.NewIdentifier(repositories, home).Identify(t.Context(), "/work/go")

		require.NoError(t, err, home)
		assert.Equal(t, golang, got, home)
	}
}

func TestIdentifyRefusesARelativeFolder(t *testing.T) {
	t.Parallel()
	identifier := project.NewIdentifier(mocks.NewRepositories(t), homeFolder)
	for _, dir := range []string{"", ".", "work/notes"} {
		_, err := identifier.Identify(t.Context(), dir)

		require.ErrorIs(t, err, project.ErrNotAbsolute, dir)
	}
}

func TestIdentifyFailsWithTheRepositories(t *testing.T) {
	t.Parallel()
	failure := errors.New("git failed")
	repositories := mocks.NewRepositories(t)
	repositories.EXPECT().Remotes(t.Context(), "/work/go", homeFolder).Return(nil, failure)
	_, err := project.NewIdentifier(repositories, homeFolder).Identify(t.Context(), "/work/go")
	require.ErrorIs(t, err, failure)

	repositories = mocks.NewRepositories(t)
	repositories.EXPECT().Remotes(t.Context(), "/work/notes", homeFolder).Return(nil, nil)
	repositories.EXPECT().Top(t.Context(), "/work/notes", homeFolder).Return("", failure)
	_, err = project.NewIdentifier(repositories, homeFolder).Identify(t.Context(), "/work/notes")
	require.ErrorIs(t, err, failure)
}

// identifierOf returns the Identifier of real repositories, for a person whose home is home.
func identifierOf(home string) project.Identifier {
	return project.NewIdentifier(gitcli.NewWith(gitcli.Options{Environ: projecttest.Environ()}), home)
}

// identifies asserts that a session in each of dirs works on want.
func identifies(t *testing.T, identifier project.Identifier, want project.Project, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		got, err := identifier.Identify(t.Context(), dir)
		require.NoError(t, err, dir)
		assert.Equal(t, want, got, dir)
	}
}

func TestEveryCheckoutOfARepositoryIsOneProject(t *testing.T) {
	t.Parallel()
	dir := projecttest.Repository(t)
	projecttest.Exec(t, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
	projecttest.Exec(t, dir, "remote", "add", "fork", "git@gitlab.com:gitlab-org/api/client-go.git")
	sub := filepath.Join(dir, "src", "cmd")
	require.NoError(t, os.MkdirAll(sub, 0o750))
	worktree := filepath.Join(t.TempDir(), "go-feature")
	projecttest.Exec(t, dir, "worktree", "add", "--quiet", "--detach", worktree)
	other := projecttest.Repository(t)
	projecttest.Exec(t, other, "remote", "add", "origin", "git@GitHub.com:Golang/Go.git")

	identifies(t, identifierOf(t.TempDir()), golang, dir, sub, worktree, other)
}

func TestARepositoryWithoutAUsableRemoteIsTheFolderOfItsMainWorkingTree(t *testing.T) {
	t.Parallel()
	identifier := identifierOf(t.TempDir())
	for name, remotes := range map[string][]string{
		"no remote":             nil,
		"a remote on no server": {"remote", "add", "origin", filepath.Join(t.TempDir(), "notes.git")},
	} {
		dir := projecttest.Init(t, filepath.Join(t.TempDir(), "notes"))
		if remotes != nil {
			projecttest.Exec(t, dir, remotes...)
		}
		sub := filepath.Join(dir, "src", "cmd")
		require.NoError(t, os.MkdirAll(sub, 0o750), name)
		worktree := filepath.Join(t.TempDir(), "notes-feature")
		projecttest.Exec(t, dir, "worktree", "add", "--quiet", "--detach", worktree)
		worktreeSub := filepath.Join(worktree, "src")
		require.NoError(t, os.Mkdir(worktreeSub, 0o750), name)

		identifies(t, identifier, notes, dir, sub, worktree, worktreeSub)
	}
}

func TestAFolderWithoutGitIsItsFolder(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "Documents", "Recipes")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	bare := filepath.Join(t.TempDir(), "notes.git")
	projecttest.Exec(t, t.TempDir(), "init", "--quiet", "--bare", bare)

	identifier := identifierOf(home)
	identifies(t, identifier, project.Project{Key: "folder:Recipes", Name: "Recipes"}, dir)
	identifies(t, identifier, project.Project{Key: "folder:notes.git", Name: "notes.git"}, bare)
	identifies(t, identifier, project.Project{}, home)
}

// The dotfiles of a person kept in a repository at the top of their home folder are no project of
// the folders under it.
func TestARepositoryOfTheHomeFolderIsNoRepositoryOfItsFolders(t *testing.T) {
	t.Parallel()
	home := projecttest.Repository(t)
	projecttest.Exec(t, home, "remote", "add", "origin", "https://github.com/kubernetes/kubernetes.git")
	recipes := filepath.Join(home, "Documents", "Recipes")
	require.NoError(t, os.MkdirAll(recipes, 0o750))
	code := projecttest.Init(t, filepath.Join(home, "code", "go"))
	projecttest.Exec(t, code, "remote", "add", "origin", "https://github.com/golang/go.git")
	local := projecttest.Init(t, filepath.Join(home, "code", "notes"))
	require.NoError(t, os.Mkdir(filepath.Join(local, "src"), 0o750))

	identifier := identifierOf(home)
	identifies(t, identifier, project.Project{}, home)
	identifies(t, identifier, project.Project{Key: "folder:Recipes", Name: "Recipes"}, recipes)
	identifies(t, identifier, golang, code)
	identifies(t, identifier, notes, filepath.Join(local, "src"))
}

func BenchmarkIdentify(b *testing.B) {
	dir := projecttest.Repository(b)
	projecttest.Exec(b, dir, "remote", "add", "origin", "https://github.com/golang/go.git")
	identifier := identifierOf(b.TempDir())
	for b.Loop() {
		if _, err := identifier.Identify(b.Context(), dir); err != nil {
			b.Fatal(err)
		}
	}
}
