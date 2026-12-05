package memory

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
)

// Module gives the API the routes of MemoryService, which take the search.Searcher, the
// records.Records and the knowledge.Knowledge of the server, and the codes of what they refuse or
// do not hold.
var Module = fx.Module("api.memory",
	api.Routes(routes),
	api.Errors(
		api.ErrorCode{Err: search.ErrEmptyQuery, Code: api.InvalidArgument, Message: "the query is empty"},
		api.ErrorCode{Err: records.ErrTooMany, Code: api.PayloadTooLarge},
		api.ErrorCode{Err: records.ErrNotFound, Code: api.NotFound, Message: "the memory holds no record of this id"},
		api.ErrorCode{Err: knowledge.ErrEmptyStatement, Code: api.InvalidArgument, Message: "the statement is empty"},
		api.ErrorCode{Err: knowledge.ErrFactNotFound, Code: api.NotFound, Message: "the memory holds no fact of this id"},
		api.ErrorCode{
			Err: knowledge.ErrFactReplaced, Code: api.InvalidArgument,
			Message: "the fact it replaces is replaced already: name the fact that replaced it",
		},
	),
)
