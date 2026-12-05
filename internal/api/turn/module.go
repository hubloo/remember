package turn

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/session"
)

// Module gives the API the routes of TurnService, which take the journal.Journal and the
// session.Ender of the server, and the code of the end of a session it refuses.
var Module = fx.Module("api.turn",
	api.Routes(routes),
	api.Errors(api.ErrorCode{Err: session.ErrInvalidEnd, Code: api.InvalidArgument}),
)
