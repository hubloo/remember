// Package sqlite reads for the doctor what the server keeps in its SQLite database, opened to read
// alone beside the server: the attempts of the work in the background.
package sqlite

import (
	"context"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	databasesqlite "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
)

// Module provides the Ledger of the database of the server of the home folder.
var Module = fx.Module("doctor.sqlite", fx.Provide(NewLedger))

// ledger reads the attempts of the database at path, which it opens for each read and closes
// after it, so that the doctor holds nothing of the database of the server.
type ledger struct {
	path string
}

// NewLedger returns the Ledger of the database of the server of home.
func NewLedger(home config.Home) doctor.Ledger {
	return ledger{path: home.Database()}
}

func (l ledger) SetAside(ctx context.Context) ([]jobs.Attempts, error) {
	db, err := databasesqlite.OpenReadOnly(ctx, l.path)
	if err != nil {
		return nil, err //nolint:wrapcheck // the error of the database says what it could not open
	}
	defer func() { _ = db.Close() }()
	return jobssqlite.NewLedger(db).SetAside(ctx) //nolint:wrapcheck // the ledger says what it could not read
}
