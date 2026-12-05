package sqlite

import "go.uber.org/fx"

// Module provides the Store of the database.
var Module = fx.Module("store.sqlite", fx.Provide(New))
