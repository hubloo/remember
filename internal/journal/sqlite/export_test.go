package sqlite

import storesqlite "github.com/hubloo/remember/internal/store/sqlite"

// The repositories of the package, bound to the units of work of the store.
var (
	Traces  = storesqlite.Bind(newTraces)
	Entries = storesqlite.Bind(newEntries)
)
