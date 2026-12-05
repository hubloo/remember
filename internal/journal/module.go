package journal

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/records"
)

// Module provides the Journal, the Writer, and the records.KindKeeper of the journal entries to the
// records (records.AsKeeper). It asks Fx for the store, the repositories of the journal
// (journal/sqlite), the Sessions of the session domain, the Documents of the index, and the models.
var Module = fx.Module("journal",
	fx.Provide(NewJournal, NewWriter, records.AsKeeper(NewKeeper)),
)
