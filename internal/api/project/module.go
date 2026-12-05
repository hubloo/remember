package project

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
)

// Module gives the API the route of ProjectService, which takes the search.Index of the server. It
// refuses nothing: it has no code of its own.
var Module = fx.Module("api.project", api.Routes(routes))
