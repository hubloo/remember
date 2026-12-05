package knowledge

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/records"
)

// Module provides the Knowledge, and the Merger and the Rewriter of its work in the background,
// one memory whose merges of a person run one at a time; the records.Keeper of the facts; and the
// works MergeWorkName and RewriteWorkName. It needs the repositories of an engine
// (knowledge/sqlite), the search, the records.Keepers, the model.Registry, the jobs.Waker, and the
// Droppers of the domains that keep records in memory.
var Module = fx.Module("knowledge",
	fx.Provide(
		fx.Annotate(newMemory, fx.As(new(Knowledge)), fx.As(new(Merger)), fx.As(new(Rewriter))),
		records.AsKeeper(newKeeper),
		// The merges of different people run side by side, those of one person one at a time.
		jobs.AsWork(NewMergeWork, jobs.Workers(mergeWorkers)),
		jobs.AsWork(NewRewriteWork),
	),
)

// mergeWorkers is how many drafts the runner merges at once: two of one person take their turns.
const mergeWorkers = 2
