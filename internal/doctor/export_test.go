package doctor

import (
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
)

// NewServerCheckWith returns the check of the server the commands of home reach, through the
// client connect returns.
func NewServerCheckWith(home config.Home, connect func() (client.Client, error)) Check {
	return serverCheck{home: home, connect: connect}
}
