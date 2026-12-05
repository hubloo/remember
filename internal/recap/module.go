package recap

import "go.uber.org/fx"

// Module provides the Builder of the recaps from the Store, the repositories of the facts and of
// the threads that the engines of internal/knowledge and internal/session provide, and the
// Machines of internal/person.
var Module = fx.Module("recap", fx.Provide(NewBuilder))
