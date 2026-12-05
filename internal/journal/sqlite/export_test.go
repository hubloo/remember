package sqlite

import storesqlite "github.com/hubloo/remember/internal/store/sqlite"

// The repositories of the package, bound to the units of work of the store, as Module gives them.
var (
	Traces  = storesqlite.Bind(newTraces)
	Entries = storesqlite.Bind(newEntries)
)

// NewTraces and NewEntries build the repositories on conn, outside units of work as well.
var (
	NewTraces  = newTraces
	NewEntries = newEntries
)
