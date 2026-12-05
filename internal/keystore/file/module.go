package file

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/keystore"
)

// Config is where the key store keeps its key.
type Config struct {
	// Dir is the folder of the key: client/ of the home folder on a machine, server/tls/ on the
	// server.
	Dir string
}

// Module provides the KeyStore of the folder of the configuration.
var Module = fx.Module("keystore", fx.Provide(func(cfg Config) keystore.KeyStore { return New(cfg.Dir) }))
