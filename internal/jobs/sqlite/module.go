package sqlite

import "go.uber.org/fx"

// Module provides the Ledger of the runner, kept in the database of the server.
var Module = fx.Module("jobs.sqlite", fx.Provide(NewLedger))
