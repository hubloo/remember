package autostart

import (
	"context"
	"fmt"
	"runtime"

	"go.uber.org/fx"
)

// systems is the group of Fx the implementations provide their System into.
const systems = `group:"autostart.systems"`

// System is an Autostart for one operating system, which Module picks when the program runs there.
type System struct {
	// GOOS names the operating system, as runtime.GOOS does.
	GOOS string
	// Open returns the Autostart of the account that runs the program; only the one picked is
	// opened.
	Open func() (Autostart, error)
}

// AsSystem annotates constructor, which returns a System, for Module to pick among the others.
func AsSystem(constructor any) any {
	return fx.Annotate(constructor, fx.ResultTags(systems))
}

// Module provides the Autostart of the system the program runs on, among the Systems the
// implementations provided; on a system none is for, one that refuses everything with
// ErrUnsupported, so that the commands can say so.
var Module = fx.Module("autostart", fx.Provide(fx.Annotate(
	func(all []System) (Autostart, error) { return pick(runtime.GOOS, all) },
	fx.ParamTags(systems),
)))

func pick(goos string, all []System) (Autostart, error) {
	var picked *System
	for i := range all {
		if all[i].GOOS != goos {
			continue
		}
		if picked != nil {
			return nil, fmt.Errorf("two autostarts are for %s", goos)
		}
		picked = &all[i]
	}
	if picked == nil {
		return unsupported{goos: goos}, nil
	}
	a, err := picked.Open()
	if err != nil {
		return nil, fmt.Errorf("open the autostart of %s: %w", goos, err)
	}
	return a, nil
}

// unsupported is the Autostart of a system no implementation is for.
type unsupported struct {
	goos string
}

func (u unsupported) Install(context.Context, Server) error {
	return u.refuse()
}

func (u unsupported) Uninstall(context.Context) error {
	return u.refuse()
}

func (u unsupported) State(context.Context) (State, error) {
	return State{}, u.refuse()
}

func (unsupported) Where() string {
	return ""
}

func (u unsupported) refuse() error {
	return fmt.Errorf("%w: remember cannot start its server with the session on %s yet: "+
		"run remember serve yourself", ErrUnsupported, u.goos)
}
