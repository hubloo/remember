package unixsocket

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/transport"
)

// Config is where the socket lives.
type Config struct {
	// Path is the path of the socket: server/remember.sock of the home folder.
	Path string
}

// Module provides the socket of the configuration as the Transport named socket, acting for the
// local machine of the Machines of the server.
var Module = fx.Module("unixsocket", fx.Provide(fx.Annotate(
	func(cfg Config, machines transport.Machines) transport.Transport { return New(cfg.Path, machines) },
	fx.ResultTags(`name:"socket"`),
)))
