// Package sqlite opens the database of the server: one SQLite file, readable by the account of the
// server alone, whose schema is migrated when the server starts.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ncruces/go-sqlite3/driver"
)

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
// takes back those an earlier start left wider.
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
	return nil
}

// connect returns the pool of connections to the database at path.
func connect(path string) (*sql.DB, error) {
	// _txlock=immediate makes every transaction take the write lock when it begins: one that reads
	// then writes (the next identifier) never sees another writer commit in between. modeof gives
	// the journal and the WAL the mode of the database. SQLite decodes %20 in a URI, not the + of a
	// form.
	query := strings.ReplaceAll(url.Values{"modeof": {path}, "_txlock": {"immediate"}}.Encode(), "+", "%20")
	dsn := (&url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: query}).String()
	db, err := driver.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	return db, nil
}
