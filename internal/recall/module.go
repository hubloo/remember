package recall

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/knowledge"
)

// Module provides the Recalls of the server, from the models of the roles (model.Module) and the
// Searcher of the index, and adds them to the Droppers of internal/knowledge, so that forgetting a
// record takes it out of the recalls kept.
var Module = fx.Module("recall",
	fx.Provide(NewRecalls),
	fx.Provide(knowledge.AsDropper(func(r Recalls) Recalls { return r })),
)
