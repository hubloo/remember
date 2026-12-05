package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// ErrUnknownMigration is returned by Migrate when the database recorded a migration the build does
// not have: a newer server migrated it, and this one would misread its schema.
var ErrUnknownMigration = errors.New("UNKNOWN_MIGRATION")

// Migrate applies, in the order of their names, the *.sql files of the sqlite folder of fsys that
// the database has not recorded yet in schema_migrations, each in a transaction of its own, and
// returns those it applied. It applies nothing and fails with ErrUnknownMigration when the database
// recorded a migration fsys does not hold.
func Migrate(ctx context.Context, db *sql.DB, fsys fs.FS) ([]string, error) {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT NOT NULL PRIMARY KEY,
		applied_at INTEGER NOT NULL
	) STRICT`); err != nil {
		return nil, fmt.Errorf("create the table of the migrations: %w", err)
	}
	names, err := fs.Glob(fsys, "sqlite/*.sql")
	if err != nil {
		return nil, fmt.Errorf("list the migrations: %w", err)
	}
	slices.Sort(names)
	versions := make([]string, len(names))
	for i, name := range names {
		versions[i] = strings.TrimSuffix(path.Base(name), ".sql")
	}
	if err := refuseUnknown(ctx, db, versions); err != nil {
		return nil, err
	}
	var applied []string
	for i, name := range names {
		done, err := migrate(ctx, db, fsys, name, versions[i])
		if err != nil {
			return applied, fmt.Errorf("apply the migration %s: %w", versions[i], err)
		}
		if done {
			applied = append(applied, versions[i])
		}
	}
	return applied, nil
}

// migrate applies one migration unless the database recorded it, and tells whether it did.
func migrate(ctx context.Context, db *sql.DB, fsys fs.FS, name, version string) (bool, error) {
	script, err := fs.ReadFile(fsys, name)
	if err != nil {
		return false, fmt.Errorf("read: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var found int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM schema_migrations WHERE version = ?", version).Scan(&found)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("look it up: %w", err)
	}
	if _, err := tx.ExecContext(ctx, string(script)); err != nil {
		return false, fmt.Errorf("run: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)",
		version, time.Now().UnixNano()); err != nil {
		return false, fmt.Errorf("record: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// refuseUnknown fails when the database recorded a migration missing from versions.
func refuseUnknown(ctx context.Context, db *sql.DB, versions []string) error {
	rows, err := db.QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		return fmt.Errorf("list the applied migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return fmt.Errorf("list the applied migrations: %w", err)
		}
		if !slices.Contains(versions, version) {
			return fmt.Errorf("the database holds the migration %s, which this build does not know: %w", version, ErrUnknownMigration)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list the applied migrations: %w", err)
	}
	return nil
}
