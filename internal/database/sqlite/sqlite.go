// Package sqlite opens the database of the server: one SQLite file, readable by the account of the
// server alone, whose schema is migrated when the server starts.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// busyTimeout is how long a write waits for the write lock another one holds, unless its context
// ends first: long enough to outlast a burst of writes, since a write that gives up is lost.
const busyTimeout = time.Minute

// Open opens the database at path, which it creates with its folder for their owner alone, and
// checks that it reads.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if err := prepare(path); err != nil {
		return nil, err
	}
	db, err := connect(path)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return db, nil
}

// prepare creates the folder of the database and the database itself for their owner only, and
// takes back those an earlier start left wider. The journal and the WAL take the mode of the
// database; the shared memory of the WAL does not, which restrict handles.
func prepare(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the folder of the database: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a folder needs its x bit to be opened
		return fmt.Errorf("restrict the folder of the database: %w", err)
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("create the database: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("restrict the database: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("create the database: %w", err)
	}
	return restrict(path)
}

// restrict gives the shared memory of the WAL to the owner of the database alone. SQLite creates it
// with the default mode of the process rather than the mode of the database, and deletes it when
// the last connection closes, so every new connection restricts it once it has opened it.
func restrict(path string) error {
	if err := os.Chmod(path+"-shm", 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("restrict the shared memory of the database: %w", err)
	}
	return nil
}

// connect returns the pool of connections to the database at path, each set up as the repositories
// expect.
func connect(path string) (*sql.DB, error) {
	// _txlock=immediate makes every transaction take the write lock when it begins: one that reads
	// then writes (the next identifier) never sees another writer commit in between. modeof gives
	// the journal and the WAL the mode of the database. SQLite decodes %20 in a URI, not the + of a
	// form.
	query := strings.ReplaceAll(url.Values{"modeof": {path}, "_txlock": {"immediate"}}.Encode(), "+", "%20")
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: query}).String()
	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error { return setUp(c, path) })
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return db, nil
}

// setUp sets up a new connection to the database at path, and gives it FTS5, which the full-text
// index of the memory is made of.
//
// synchronous = FULL syncs the WAL on every commit: with NORMAL, a power loss may undo the last
// commits, and an identifier the server gave would be given again to another record. secure_delete
// overwrites what a deletion frees, so that what a person forgets leaves nothing in the free pages
// of the file. journal_size_limit = 0 cuts the WAL, each time it starts over from its beginning, to
// what the new log holds: SQLite otherwise writes over the old log without cutting it, and the
// frames past the new ones would keep, as long as the file, the pages from before a deletion; any
// larger limit would keep that much of them. temp_store = MEMORY keeps the sorts and the temporary
// indexes of a query out of temporary files, which would hold what a session holds outside the
// folder of the database.
func setUp(c *sqlite3.Conn, path string) error {
	if err := c.Exec(fmt.Sprintf(
		"PRAGMA journal_mode = WAL; PRAGMA journal_size_limit = 0; PRAGMA synchronous = FULL; "+
			"PRAGMA foreign_keys = ON; PRAGMA busy_timeout = %d; PRAGMA secure_delete = ON; "+
			"PRAGMA temp_store = MEMORY",
		busyTimeout.Milliseconds())); err != nil {
		return fmt.Errorf("set up the connection: %w", err)
	}
	// A read opens the WAL, and with it the shared memory, even on a database that has just switched
	// to WAL.
	if err := c.Exec("SELECT count(*) FROM sqlite_schema"); err != nil {
		return fmt.Errorf("open the WAL: %w", err)
	}
	if err := restrict(path); err != nil {
		return err
	}
	return fts5.Register(c) //nolint:wrapcheck // registers a module, which only fails out of memory
}
