package project

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/pkg/kit/config"
)

// Module provides the Identifier of the person who runs remember. The Repositories it reads come
// from the module of an implementation, such as gitcli.
var Module = fx.Module("project", fx.Provide(NewHomeIdentifier))

// NewHomeIdentifier returns the Identifier reading the repositories of the machine through
// repositories, for the person whose home folder the process runs with.
func NewHomeIdentifier(repositories Repositories) (Identifier, error) {
	home, err := config.Home()
	if err != nil {
		return nil, err
	}
	return NewIdentifier(repositories, home), nil
}
