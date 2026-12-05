package sqlite

import (
	"go.uber.org/fx"

	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Module gives Fx the repositories of the journal, each bound to a unit of work of the store: the
// store.Repository[journal.Traces] and the store.Repository[journal.Entries] that the journal and
// the end of a session ask for.
var Module = fx.Module("journal.sqlite",
	fx.Supply(storesqlite.Bind(newTraces), storesqlite.Bind(newEntries)),
)
