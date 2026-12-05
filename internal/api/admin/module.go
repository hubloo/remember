package admin

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/records"
)

// Module gives the API the routes of AdminService, which take the person.Pairing, the
// person.Directory, the records.Records, the embedding.Embedder and the download.Fetches of the
// server, and the codes of what they refuse or do not know.
var Module = fx.Module("api.admin",
	api.Routes(routes),
	api.Errors(
		api.ErrorCode{Err: errNotLocal, Code: api.NotFound, Message: "no route serves this path"},
		api.ErrorCode{Err: person.ErrInvalidArgument, Code: api.InvalidArgument},
		api.ErrorCode{Err: person.ErrNetworkOff, Code: api.NetworkOff},
		api.ErrorCode{Err: person.ErrPublicURLMissing, Code: api.PublicURLMissing},
		api.ErrorCode{Err: person.ErrPersonNotFound, Code: api.NotFound, Message: "the server knows no person of this name"},
		api.ErrorCode{Err: person.ErrMachineNotFound, Code: api.NotFound, Message: "the server knows no machine of this id"},
		api.ErrorCode{Err: person.ErrNoOwner, Code: api.Unavailable, Message: "the server has not made its owner yet: try again later"},
		api.ErrorCode{Err: records.ErrInvalidRestore, Code: api.InvalidArgument},
		api.ErrorCode{Err: records.ErrTooMany, Code: api.PayloadTooLarge},
	),
)
