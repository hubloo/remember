package person

import (
	"errors"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

// Module provides the people of the server as the Pairing and the Directory of the administration,
// the Machines of the transports and the Machines of the recap, and makes the owner and the
// server's own machine as the server starts; and the Sightings of the transports, which write from
// the start of the server to its stop. The repositories come from the module of an implementation,
// such as sqlite; the server supplies the Owner, and in mtls the key store of the server, without
// which the server does not start.
var Module = fx.Module("person",
	fx.Provide(fx.Private, provide),
	fx.Provide(
		func(p People) Pairing { return p },
		func(p People) Directory { return p },
		func(p People) transport.Machines { return p },
		func(p People) recap.Machines { return p },
		func(in params) transport.Sightings {
			return NewSightings(in.Lifecycle, in.repositories(), time.Now, in.Log)
		},
	),
	// The owner is made as the server starts, even before anything asks for the people.
	fx.Invoke(func(People) {}),
)

// params are what the people take from Fx.
type params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Store     store.Store
	People    store.Repository[PersonRepository]
	Machines  store.Repository[MachineRepository]
	Codes     store.Repository[CodeRepository]
	Owner     Owner
	Network   config.Network
	// Keys is the key store of the server, which proves it to its machines in mtls: absent in the
	// other modes.
	Keys keystore.KeyStore `optional:"true"`
	// Releaser runs the work held for the credentials a machine removed gave: absent where no work
	// runs in the background.
	Releaser jobs.Releaser `optional:"true"`
	Log      zerolog.Logger
}

// provide returns the People of the graph, and registers the start that makes the owner. Fx runs
// it after the start that migrates the database, which the store it takes needs, and before the
// start of whatever takes the people, such as the transports, which serve the owner at once. In
// mtls, a graph without the key store of the server fails before the server starts, rather than
// at its first pairing code.
func provide(in params) (People, error) {
	var key ServerKey
	if in.Keys != nil {
		key = in.Keys
	}
	if in.Network.Mode == config.NetworkMTLS && key == nil {
		return nil, errors.New("pair the machines in mtls: the server has no key store, whose key the pairing codes pin")
	}
	p := New(in.repositories(), Options{Owner: in.Owner, Network: in.Network, ServerKey: key, Releaser: in.Releaser}, in.Log)
	in.Lifecycle.Append(fx.StartHook(p.EnsureOwner))
	return p, nil
}

// repositories returns the repositories of in.
func (in params) repositories() Repositories {
	return Repositories{Store: in.Store, People: in.People, Machines: in.Machines, Codes: in.Codes}
}
