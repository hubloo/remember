package sqlite

import storesqlite "github.com/hubloo/remember/internal/store/sqlite"

// Traces is the repository of the traces, bound to the units of work of the store.
var Traces = storesqlite.Bind(newTraces)
