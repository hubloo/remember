package api

import (
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/transport"
)

// Params are what the listeners serve, and the transports they serve it on.
type Params struct {
	fx.In

	Routes []Route     `group:"api.routes"`
	Errors []ErrorCode `group:"api.errors"`
	// Socket is the transport of the Unix socket.
	Socket transport.Transport `name:"socket"`
	// Network is the transport of the machines; absent while the network is off.
	Network transport.Network `optional:"true"`
	Log     zerolog.Logger
}

// Listeners are the listeners of the server, for transport.Module to serve.
type Listeners struct {
	fx.Out

	Listeners []transport.Listener `group:"listeners,flatten"`
}

// NewListeners returns the listeners of the server: the socket, serving every route but the join,
// for the server's own account; the network, when there is one, serving every route but those of
// the administration to the paired machines, and the join alone to the machines joining. It refuses
// a route that cannot be served (Handle), or an error code that cannot be answered (ErrorCode).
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
	}}}
	if p.Network != nil {
		network := transport.Listener{
			Name: "network", Transport: p.Network, Handler: logged("network", h.network, log), Refuse: h.refuse,
		}
		if h.join != nil {
			network.Join = logged("network", h.join, log)
		}
		out.Listeners = append(out.Listeners, network)
	}
	return out, nil
}
