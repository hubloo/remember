package config

import "go.uber.org/fx"

// Module provides the configuration of the server, loaded once at start, and each of its parts
// alone, for the modules that take only one of them.
var Module = fx.Module("config", fx.Provide(LoadServer, partsOf))

// parts are the parts of the configuration of the server, each provided alone.
type parts struct {
	fx.Out

	Home      Home
	Log       Log
	Providers Providers
	Models    Models
	Embedding Embedding
	Network   Network
}

// partsOf splits s into its parts.
func partsOf(s Server) parts {
	return parts{
		Home:      s.Home,
		Log:       s.Log,
		Providers: s.Providers,
		Models:    s.Models,
		Embedding: s.Embedding,
		Network:   s.Network,
	}
}
