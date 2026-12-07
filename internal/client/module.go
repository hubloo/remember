package client

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
)

// Module provides the Client of the server of the commands, in JSON, the Admin of the server of
// this machine, and the mcp.Memory of the tools over the Client. It takes the config.Home of the
// command and the keystore.KeyStore of the key of the machine, which the module of an
// implementation provides, such as the keystore file one in the folder of the client.
var Module = fx.Module("client", fx.Provide(
	func(home config.Home, keys keystore.KeyStore) (Client, error) { return New(home, keys) },
	func(home config.Home) (Admin, error) { return NewAdmin(home) },
	NewMemory,
))
