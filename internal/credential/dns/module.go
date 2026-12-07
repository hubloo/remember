package dns

import "go.uber.org/fx"

// Module provides the credential.Resolver of the system.
var Module = fx.Module("credential.dns", fx.Provide(NewResolver))
