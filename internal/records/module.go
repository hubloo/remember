package records

import "go.uber.org/fx"

// Module provides the Keepers, over the KindKeeper every domain that keeps a kind gives Fx
// (AsKeeper), and the Records that read and restore through them on the store.Store of the server.
var Module = fx.Module("records",
	fx.Provide(
		fx.Annotate(NewKeepers, fx.ParamTags(KeepersGroup)),
		NewRecords,
	),
)
