package sealed

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/secret"
)

// Module provides the keys of the providers sealed in the Paths of the server, as the Keys and as
// the Reader of the model, and reads or makes the key of the server as the server starts: a key of
// the server that cannot be read stops the start, rather than the first call of a model.
var Module = fx.Module("secret",
	fx.Provide(fx.Private, newSealed),
	fx.Provide(
		func(s *sealed) secret.Keys { return s },
		func(s *sealed) secret.Reader { return s },
	),
	fx.Invoke(func(lc fx.Lifecycle, s *sealed) {
		lc.Append(fx.StartHook(func() error {
			_, err := s.cipher()
			return err
		}))
	}),
)
