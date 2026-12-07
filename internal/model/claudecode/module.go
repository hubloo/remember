package claudecode

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/model"
)

// Module registers the Factory of the type claude-code with the registry of the models. Its models
// read the keys of their providers from the secret.Reader of the application, and the credentials
// of the people from its credential.Source.
var Module = fx.Module("claudecode", fx.Provide(model.AsFactory(NewFactory)))
