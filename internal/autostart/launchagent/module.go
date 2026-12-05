package launchagent

import (
	"os"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/pkg/kit/config"
)

// Module gives autostart.Module the LaunchAgent of the account that runs the program, on macOS.
var Module = fx.Module("autostart.launchagent", fx.Provide(autostart.AsSystem(func() autostart.System {
	return autostart.System{GOOS: "darwin", Open: Open}
})))

// Open returns the Autostart of the account that runs the program, which loads its job through
// /bin/launchctl.
func Open() (autostart.Autostart, error) {
	home, err := config.Home()
	if err != nil {
		return nil, err //nolint:wrapcheck // already says what failed
	}
	return New(home, NewLaunchctl(Launchctl, os.Getuid())), nil
}
