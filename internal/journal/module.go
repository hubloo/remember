package journal

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/records"
)

// writers is how many traces the work of the journal writes at once: a turn ends every minute or
// so in a busy session, and the strong model takes seconds for each; the bounds of the model calls
// hold the rest back.
const writers = 2

// Module provides the Journal, the Writer, the records.KindKeeper of the journal entries to the
// records (records.AsKeeper), and the work WorkName to the runner of the work in the background
// (jobs.AsWork). It asks Fx for the store, the repositories of the journal (journal/sqlite), the
// Sessions of the session domain, the Documents of the index, and the models.
var Module = fx.Module("journal",
	fx.Provide(
		NewJournal,
		NewWriter,
		records.AsKeeper(NewKeeper),
		jobs.AsWork(NewWork, jobs.Workers(writers)),
	),
)
