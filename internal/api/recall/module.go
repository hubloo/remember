package recall

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/recall"
)

// Module gives the API the routes of RecallService, which take the recall.Recalls of the server,
// and the codes of the recalls it refuses or does not keep.
var Module = fx.Module("api.recall",
	api.Routes(routes),
	api.Errors(
		api.ErrorCode{Err: recall.ErrInvalidRecall, Code: api.InvalidArgument},
		api.ErrorCode{Err: errNotFound, Code: api.NotFound, Message: "the server keeps no recall of this turn"},
	),
)
