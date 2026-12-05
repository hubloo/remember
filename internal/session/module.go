package session

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/records"
)

// Module provides the Ender of the sessions, the keepers of the summaries and of the threads for
// internal/records, and the work of the ends for internal/jobs. The repositories come from the
// implementations of the domains (session/sqlite, journal/sqlite, knowledge/sqlite, search/sqlite).
var Module = fx.Module("session",
	fx.Provide(NewEnder),
	fx.Provide(records.AsKeeper(NewSummaryKeeper), records.AsKeeper(NewThreadKeeper)),
	fx.Provide(jobs.AsWork(NewEndWork, jobs.Workers(endWorkers))),
)
