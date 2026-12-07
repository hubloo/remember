package sqlite

import "go.uber.org/fx"

// Module provides the Repository of the credentials of the people, kept in the database of the
// server.
var Module = fx.Module("credential.sqlite", fx.Provide(NewRepository))
