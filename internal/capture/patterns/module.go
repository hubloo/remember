package patterns

import "go.uber.org/fx"

// Module provides the filter of the known formats of secrets as the SecretFilter.
var Module = fx.Module("patterns", fx.Provide(New))
