package config

import (
	"cmp"

	"github.com/hubloo/remember/pkg/kit/config"
)

// Install is what `remember install` writes into the environment of the server it installs,
// beyond its home folder.
type Install struct {
	// Network holds the settings of the network its command line gives, or else its environment,
	// or else the server it replaces: written into the environment of the server, they win over
	// the file, as they would for `remember serve` run there. A setting none gives stays empty, for
	// the file to decide.
	Network Network
	// Path is the PATH of its shell: launchd starts a job with /usr/bin:/bin:/usr/sbin:/sbin
	// alone, and the server runs claude for its models, which lives elsewhere.
	Path string
}

// LoadInstall reads the configuration of the server `remember install` installs with the settings
// of the network of its command line, flags, and those of the server installed already, installed,
// each empty when not given: a setting of flags wins over the environment, which wins over the
// server installed, which wins over the file. An install run again without flags keeps the network
// of the server it replaces. It refuses what LoadServer refuses, creates nothing, and returns what
// the install writes into the environment of the server.
func LoadInstall(flags, installed Network) (Server, Install, error) {
	env, err := config.Load[environment]()
	if err != nil {
		return Server{}, Install{}, err
	}
	env.Network = cmp.Or(string(flags.Mode), env.Network, string(installed.Mode))
	env.Address = cmp.Or(flags.Address, env.Address, installed.Address)
	env.PublicURL = cmp.Or(flags.PublicURL, env.PublicURL, installed.PublicURL)
	s, err := env.server()
	if err != nil {
		return Server{}, Install{}, err
	}
	return s, Install{
		Network: Network{Mode: NetworkMode(env.Network), Address: env.Address, PublicURL: env.PublicURL},
		Path:    env.Path,
	}, nil
}
