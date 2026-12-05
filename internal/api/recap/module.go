package recap

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
)

// Module gives the API the route of RecapService, which takes the recap.Builder of the server. The
// recap refuses nothing: it has no code of its own.
var Module = fx.Module("api.recap", api.Routes(routes))
