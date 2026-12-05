package project

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// origin is the remote a clone makes, which names the repository a checkout comes from.
const origin = "origin"

// folderKey prefixes the key of a folder, which a repository on a server never starts with.
const folderKey = "folder:"

type identifier struct {
	repositories Repositories
	// home is the home folder of the person, empty when it is no absolute path.
	home string
}

// NewIdentifier returns the Identifier reading the repositories of the machine through
// repositories, for the person whose home folder is home.
func NewIdentifier(repositories Repositories, home string) Identifier {
	i := &identifier{repositories: repositories}
	if filepath.IsAbs(home) {
		i.home = filepath.Clean(home)
	}
	return i
}

func (i *identifier) Identify(ctx context.Context, dir string) (Project, error) {
	if !filepath.IsAbs(dir) {
		return Project{}, fmt.Errorf("%q: %w", dir, ErrNotAbsolute)
	}
	dir = filepath.Clean(dir)
	if i.personal(dir) {
		return Project{}, nil
	}
	// The home folder is the ceiling: the repository of the dotfiles of the person is no
	// repository of the folders under it.
	remotes, err := i.repositories.Remotes(ctx, dir, i.home)
	if err != nil {
		return Project{}, fmt.Errorf("read the remotes of %s: %w", dir, err)
	}
	if p, ok := ofRemotes(remotes); ok {
		return p, nil
	}
	top, err := i.repositories.Top(ctx, dir, i.home)
	if err != nil {
		return Project{}, fmt.Errorf("find the top of the repository of %s: %w", dir, err)
	}
	folder := dir
	if top != "" && !i.personal(filepath.Clean(top)) {
		folder = top
	}
	name := filepath.Base(folder)
	return Project{Key: folderKey + name, Name: name}, nil
}

// personal tells whether dir is the home folder or the root, which hold every project of the
// person rather than one.
func (i *identifier) personal(dir string) bool {
	return filepath.Dir(dir) == dir || (i.home != "" && dir == i.home)
}

// ofRemotes returns the project the remote origin names, else the first remote in name order that
// names one, and false when none does.
func ofRemotes(remotes []Remote) (Project, bool) {
	byName := slices.SortedFunc(slices.Values(remotes), func(a, b Remote) int {
		return strings.Compare(a.Name, b.Name)
	})
	var first Project
	for _, r := range byName {
		p, ok := OfRemote(r.URL)
		switch {
		case !ok:
		case r.Name == origin:
			return p, true
		case first.IsZero():
			first = p
		}
	}
	return first, !first.IsZero()
}
