package mtls

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
)

// Config is where the server listens.
type Config struct {
	// Address is the address the server listens on: network.address of the configuration.
	Address string
}

// Module provides the Network of the server in mutual TLS, with the key of the key store of the
// server.
var Module = fx.Module("mtls", fx.Provide(
	func(cfg Config, keys keystore.KeyStore, machines transport.Machines, log zerolog.Logger) transport.Network {
		return New(cfg.Address, keys, machines, log)
	},
))
