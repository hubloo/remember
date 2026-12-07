package credential

import "go.uber.org/fx"

// Module provides the credentials of the people as the Keeper of the API and the Source of the
// model, sealed by the secret.Sealer of the server, the work their failures held released by the
// jobs.Releaser. The Repository comes from the module of an implementation, such as sqlite.
var Module = fx.Module("credential", fx.Provide(NewKeeper, NewSource))
