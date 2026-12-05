package pairing

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/person"
)

// Module gives the API the route of PairingService, which takes the person.Pairing of the server,
// and the codes of the joins it refuses.
var Module = fx.Module("api.pairing",
	api.Routes(routes),
	api.Errors(
		api.ErrorCode{Err: person.ErrInvalidArgument, Code: api.InvalidArgument},
		api.ErrorCode{Err: person.ErrPairingRefused, Code: api.PairingRefused},
	),
)
