package gitcli

import "go.uber.org/fx"

// Module provides the Repositories of the project: git by its command line.
var Module = fx.Module("gitcli", fx.Provide(New))
