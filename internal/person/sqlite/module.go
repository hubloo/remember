package sqlite

import (
	"go.uber.org/fx"

	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Module provides the repositories of the people, each bound to the units of work of the SQLite
// store.
var Module = fx.Module("person.sqlite",
	fx.Supply(storesqlite.Bind(newPeople), storesqlite.Bind(newMachines), storesqlite.Bind(newCodes)),
)
