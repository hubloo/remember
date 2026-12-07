package sealed

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/secret"
)

// Module provides the keys of the providers sealed in the Paths of the server, as the Keys and as
// the Reader of the model, and the Sealer of the secrets of the database, under the same key. As the server starts, it sweeps what a making of the key of the server
// left, and reads or makes the key: a key of the server that cannot be read stops the start, rather
// than the first call of a model, and a key made while others are sealed is logged as a warning.
var Module = fx.Module("secret",
	fx.Provide(fx.Private, newSealed),
	fx.Provide(
		func(s *sealed) secret.Keys { return s },
		func(s *sealed) secret.Reader { return s },
		func(s *sealed) secret.Sealer { return s },
	),
	fx.Invoke(func(lc fx.Lifecycle, s *sealed, log zerolog.Logger) {
		lc.Append(fx.StartHook(func() error { return s.start(log) }))
	}),
)
