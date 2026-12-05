package model

import "go.uber.org/fx"

// factories is the group of Fx the factories of the implementations join.
const factories = `group:"model_factories"`

// Module provides the Registry of the models, from the providers and the roles of the
// configuration (config.Module) and the factories the implementations register with AsFactory. A
// configuration the registry refuses stops the start.
var Module = fx.Module("model",
	fx.Provide(fx.Annotate(NewRegistry, fx.ParamTags(``, ``, factories))),
)

// AsFactory annotates the constructor of the Factory of an implementation, so that the Registry of
// Module finds it.
func AsFactory(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Factory)), fx.ResultTags(factories))
}
