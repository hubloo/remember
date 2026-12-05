// Package project tells which project a session works on, from the folder it works in, on the
// machine of the session: the repository the git remote of the folder names, wherever and however
// it is checked out, else the folder itself. Remember files the memory of a person by the key of
// the project, so that every machine, clone and worktree of one repository shares it.
package project

import (
	"context"
	"errors"
	"path"
	"strings"
)

// ErrNotAbsolute is returned for a folder given by a relative path, which names no folder of its
// own.
var ErrNotAbsolute = errors.New("PROJECT_DIR_NOT_ABSOLUTE")

// Project is what a session works on. Its zero value is no project: the session has the level of
// its person alone.
type Project struct {
	// Key identifies the project on every machine: host/owner/repo for a repository on a server,
	// such as github.com/golang/go, every group of the path kept (gitlab.com/group/sub/repo);
	// folder:<name> for a folder.
	Key string
	// Organization is host/owner, the host and the first segment of the path of a repository,
	// such as github.com/golang; empty for a folder, and for a repository whose path has one
	// segment alone.
	Organization string
	// Name is the last segment of the path of a repository, or the name of a folder.
	Name string
}

// IsZero tells whether p is no project: a session in the home folder or at the root works on
// everything of its person, and has the level of its person alone.
func (p Project) IsZero() bool {
	return p == Project{}
}

// NameOf returns the name of the project whose key is key, which it is read from: the name of a
// folder, or the last segment of the path of a repository.
func NameOf(key string) string {
	if name, ok := strings.CutPrefix(key, folderKey); ok {
		return name
	}
	return path.Base(key)
}

// Identifier tells which project a session works on.
type Identifier interface {
	// Identify returns the project of a session working in dir, an absolute path. In a git
	// repository, it is the repository the remote origin names, else the first remote in name
	// order that names one: a subfolder, a linked worktree, a clone or another checkout of the
	// repository are one project. A repository without such a remote is the folder at the top of
	// its main working tree, known by its name, the same from a subfolder and from a linked
	// worktree; a folder without git is the folder dir. A repository whose top is the home folder,
	// the dotfiles of its person, holds no project: the folders under it are folders without git.
	// The home folder and the root are no project: the zero Project, without error. A relative
	// dir is refused with ErrNotAbsolute.
	Identify(ctx context.Context, dir string) (Project, error)
}

// Remote is a remote of a git repository.
type Remote struct {
	// Name is its name, such as origin.
	Name string
	// URL is the URL git fetches it from, its url.<base>.insteadOf rewrites applied. It may hold
	// credentials, which no project keeps: it is never kept nor logged.
	URL string
}

// Repositories reads the git repositories of the machine. Every call is quick, and reaches no
// network. The repository of a folder is looked for in the folder and in its parents, but never
// in ceiling for a folder under it: a folder under ceiling that no repository of its own holds is
// in no repository. An empty ceiling leaves every parent.
type Repositories interface {
	// Remotes lists the remotes of the repository dir is in, from its top, one of its subfolders,
	// one of its linked worktrees or its git directory, each with the URL git fetches it from:
	// none when the repository has none, or when dir is in no repository.
	Remotes(ctx context.Context, dir, ceiling string) ([]Remote, error)
	// Top returns the folder at the top of the main working tree of the repository dir is in, the
	// same from that tree, one of its subfolders, one of its linked worktrees or its git
	// directory: empty when dir is in no repository, or in one whose main working tree it cannot
	// tell, a bare repository and its worktrees among others.
	Top(ctx context.Context, dir, ceiling string) (string, error)
}
