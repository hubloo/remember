package sqlite

import (
	"go.uber.org/fx"

	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Module provides the repositories of the sessions, each bound to the units of work of the SQLite
// store: the sessions twice, as the domain and as the journal ask for them, the summaries and the
// threads.
var Module = fx.Module("session.sqlite",
	fx.Supply(
		storesqlite.Bind(newSessions),
		storesqlite.Bind(newJournalSessions),
		storesqlite.Bind(newSummaries),
		storesqlite.Bind(newThreads),
	),
)
