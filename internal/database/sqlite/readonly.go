package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
)

// OpenReadOnly opens the database at path to read it alone, beside the server that writes it, as
// the doctor does: it creates nothing, neither the database, which is fs.ErrNotExist when it is not
// there, nor its WAL, migrates nothing and writes nothing. A server that runs holds the WAL and its
// shared memory, which the reader shares; without them, the database is read as a file no one
// writes, its WAL, if a crash left one alone, left for the server to recover as it starts.
func OpenReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	params := url.Values{"mode": {"ro"}}
	if !exists(path+"-wal") || !exists(path+"-shm") {
		params.Set("immutable", "1")
	}
	// SQLite decodes %20 in a URI, not the + of a form.
	query := strings.ReplaceAll(params.Encode(), "+", "%20")
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: query}).String()
	db, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		if err := c.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d; PRAGMA temp_store = MEMORY", busyTimeout.Milliseconds())); err != nil {
			return fmt.Errorf("set up the connection: %w", err)
		}
		if err := c.Exec("SELECT count(*) FROM sqlite_schema"); err != nil {
			return fmt.Errorf("read the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return db, nil
}

// exists tells whether a file is at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
