package embedding

import "go.uber.org/fx"

// factoriesGroup is the Fx group of the factories of the implementations.
const factoriesGroup = `group:"embedding.factories"`

// Module provides the Registry of the factories the implementations add with AsFactory.
var Module = fx.Module("embedding", fx.Provide(fx.Annotate(NewRegistry, fx.ParamTags(factoriesGroup))))

// AsFactory annotates the constructor of a Factory so that Fx adds it to the Registry.
func AsFactory(constructor any) any {
	return fx.Annotate(constructor, fx.As(new(Factory)), fx.ResultTags(factoriesGroup))
}
