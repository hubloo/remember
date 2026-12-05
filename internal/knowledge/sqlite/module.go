package sqlite

import (
	"go.uber.org/fx"

	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Module provides the repositories of the knowledge bound to the units of work of the store: the
// store.Repository of knowledge.Facts, which the recap reads as well, of knowledge.Drafts, which
// the end of a session adds to, and of knowledge.Rewrites.
var Module = fx.Module("knowledge.sqlite",
	fx.Supply(
		storesqlite.Bind(newFacts),
		storesqlite.Bind(newDrafts),
		storesqlite.Bind(newRewrites),
	),
)
