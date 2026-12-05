package transport

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"
)

// Listeners are the listeners the modules of the server provide in the group "listeners".
type Listeners struct {
	fx.In

	Listeners []Listener `group:"listeners"`
}

// Module serves every listener of the group "listeners" for the life of the process.
var Module = fx.Module("transport", fx.Invoke(func(
	lc fx.Lifecycle, shutdowner fx.Shutdowner, in Listeners, log zerolog.Logger,
) {
	for _, l := range in.Listeners {
		Serve(lc, shutdowner, l, log)
	}
}))
