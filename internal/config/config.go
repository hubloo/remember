// Package config holds the configuration of Remember (docs/conventions/config.md): the home folder
// and the log every command shares, read from the environment, and the configuration of the
// server, its file over the defaults and the environment over its file.
package config

import "github.com/hubloo/remember/pkg/kit/config"

// Log is how a process of Remember logs.
type Log struct {
	// Level is one of debug, info, warn and error.
	Level string
	// Pretty writes human-readable lines instead of JSON lines.
	Pretty bool
}

// Client is the configuration of a command: the home folder and the log. The hooks, the MCP server
// of a session and the administration of the server take nothing else.
type Client struct {
	Home Home
	Log  Log
}

// environment is what Remember reads from the environment: what every command reads, and the
// settings of the network of the server, which win over its file. A variable left empty counts as
// unset.
type environment struct {
	Home      string `env:"REMEMBER_HOME"`
	LogLevel  string `env:"REMEMBER_LOG_LEVEL" envDefault:"info"`
	LogPretty bool   `env:"REMEMBER_LOG_PRETTY"`
	Network   string `env:"REMEMBER_NETWORK"`
	Address   string `env:"REMEMBER_ADDRESS"`
	PublicURL string `env:"REMEMBER_PUBLIC_URL"`
	// Path is read by the install alone, for the server it installs.
	Path string `env:"PATH"`
}

// LoadClient reads the configuration of a command from the environment, and refuses a home folder
// Check refuses.
func LoadClient() (Client, error) {
	env, err := config.Load[environment]()
	if err != nil {
		return Client{}, err
	}
	return env.client()
}

// client is the configuration of a command the environment gives.
func (e environment) client() (Client, error) {
	home, err := homeAt(e.Home)
	if err != nil {
		return Client{}, err
	}
	return Client{Home: home, Log: Log{Level: e.LogLevel, Pretty: e.LogPretty}}, nil
}
