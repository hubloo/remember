package api

import (
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/transport"
)

// Module provides the listeners of the server to transport.Module: the socket, and the network
// when the configuration turns it on. They serve the routes the modules of the services give with
// Routes, GET /v1/version among them, and answer the errors of the sentinels the domains give with
// Errors.
var Module = fx.Module("api",
	fx.Provide(NewListeners),
	Routes(versionRoutes),
)

// Routes gives the API the routes constructor returns, a []Route, for the module of a service to
// provide; constructor takes what the routes need from Fx.
func Routes(constructor any) fx.Option {
	return fx.Provide(fx.Annotate(constructor, fx.ResultTags(`group:"api.routes,flatten"`)))
}

// Errors gives the API the codes of the sentinel errors of a domain, for its module to provide.
func Errors(codes ...ErrorCode) fx.Option {
	return fx.Provide(fx.Annotate(
		func() []ErrorCode { return codes },
		fx.ResultTags(`group:"api.errors,flatten"`),
	))
}

// Params are what the listeners serve, and the transports they serve it on.
type Params struct {
	fx.In

	Routes []Route     `group:"api.routes"`
	Errors []ErrorCode `group:"api.errors"`
	// Socket is the transport of the Unix socket.
	Socket transport.Transport `name:"socket"`
	// Network is the transport of the machines; absent while the network is off.
	Network transport.Network `optional:"true"`
	// Sightings is told the machine of each request the listeners serve.
	Sightings transport.Sightings
	Log       zerolog.Logger
}

// Listeners are the listeners of the server, for transport.Module to serve.
type Listeners struct {
	fx.Out

	Listeners []transport.Listener `group:"listeners,flatten"`
}

// NewListeners returns the listeners of the server: the socket, serving every route but the join,
// for the server's own account; the network, when there is one, serving every route but those of
// the administration to the paired machines, and the join alone to the machines joining. Both tell
// the sightings the machine of each request they serve. It refuses a route that cannot be served
// (Handle), or an error code that cannot be answered (ErrorCode).
func NewListeners(p Params) (Listeners, error) {
	return newListeners(p, time.Now)
}

// newListeners is NewListeners with the clock of the limit of the joins.
func newListeners(p Params, now func() time.Time) (Listeners, error) {
	log := p.Log.With().Str("module", "api").Logger()
	h, err := newHandlers(p.Routes, p.Errors, log, now)
	if err != nil {
		return Listeners{}, err
	}
	out := Listeners{Listeners: []transport.Listener{{
		Name: "socket", Transport: p.Socket, Handler: logged("socket", h.socket, log), Refuse: h.refuse,
		Sightings: p.Sightings,
	}}}
	if p.Network != nil {
		network := transport.Listener{
			Name: "network", Transport: p.Network, Handler: logged("network", h.network, log), Refuse: h.refuse,
			Sightings: p.Sightings,
		}
		if h.join != nil {
			network.Join = logged("network", h.join, log)
		}
		out.Listeners = append(out.Listeners, network)
	}
	return out, nil
}
