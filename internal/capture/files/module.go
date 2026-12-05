package files

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/config"
)

// Module provides the queues of the sessions as files of the queue folder of the home folder, of
// the default limit.
var Module = fx.Module("capturefiles", fx.Provide(func(home config.Home, log zerolog.Logger) capture.Queue {
	return New(home.Queue(), DefaultLimit, log)
}))
