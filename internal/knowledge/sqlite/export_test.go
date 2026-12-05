package sqlite

import storesqlite "github.com/hubloo/remember/internal/store/sqlite"

// The repositories as the module binds them to the units of work of the store.
var (
	Facts    = storesqlite.Bind(newFacts)
	Drafts   = storesqlite.Bind(newDrafts)
	Rewrites = storesqlite.Bind(newRewrites)
)
