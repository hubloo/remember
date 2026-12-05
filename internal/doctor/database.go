package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/internal/config"
)

// databaseCheck tells whether the database of the server, and the folder it lives in, are for
// their owner alone: the database holds the memory of every person of the server.
type databaseCheck struct {
	home config.Home
}

// NewDatabaseCheck returns the check of the database of the server of home.
func NewDatabaseCheck(home config.Home) Check {
	return databaseCheck{home: home}
}

func (databaseCheck) Name() string { return "database" }

func (c databaseCheck) Run(context.Context) Result {
	database := c.home.Database()
	folder := filepath.Dir(database)
	if r, ok := c.mode(folder, 0o700, true); !ok {
		return r
	}
	// SQLite writes its journal beside the database, with the mode of the database, while the server
	// runs.
	for _, file := range []string{database, database + "-wal", database + "-shm"} {
		if r, ok := c.mode(file, 0o600, file != database); !ok {
			return r
		}
	}
	info, err := os.Stat(database)
	if err != nil {
		return Fail(fmt.Sprintf("the database cannot be read: %v", err), "make sure your account can read "+database)
	}
	return OK(fmt.Sprintf("%s, %s, for its owner alone", database, size(info.Size())))
}

// mode checks that the file at path is for its owner alone, as want says; a file that may be
// absent passes when it is.
func (c databaseCheck) mode(path string, want fs.FileMode, mayBeAbsent bool) (Result, bool) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && mayBeAbsent:
		return Result{}, true
	case errors.Is(err, fs.ErrNotExist):
		return Fail(path+" does not exist: the server keeps no memory on this machine",
			"start the server: `remember install`"), false
	case err != nil:
		return Fail(fmt.Sprintf("%s cannot be read: %v", path, err), "make sure your account can read "+path), false
	}
	if perm := info.Mode().Perm(); perm&^want != 0 {
		return Fail(fmt.Sprintf("%s has the mode %04o, open to others than its owner (%04o)", path, perm, want),
			fmt.Sprintf("run `chmod %o %s`", want, path)), false
	}
	return Result{}, true
}

// size writes a number of bytes as people read it: 12 KB, 3.4 MB.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, prefix := float64(n)/unit, 0
	for value >= unit && prefix < 3 {
		value /= unit
		prefix++
	}
	return fmt.Sprintf("%.1f %cB", value, "KMGT"[prefix])
}
