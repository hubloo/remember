package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
)

// fixJoin is how a machine joins its server again.
const fixJoin = "join the server again: `remember join <code>`, with a code `remember pair` makes on the server"

// pairingCheck tells whether this machine can read its pairing with its server, which every
// command reads to reach it.
type pairingCheck struct {
	home config.Home
}

// NewPairingCheck returns the check of the pairing of this machine, kept in the folder of the
// client of home.
func NewPairingCheck(home config.Home) Check {
	return pairingCheck{home: home}
}

func (pairingCheck) Name() string { return "pairing" }

func (c pairingCheck) Run(context.Context) Result {
	dir := c.home.ClientDir()
	file := filepath.Join(dir, client.PairingFile)
	p, err := client.ReadPairing(dir)
	switch {
	case errors.Is(err, client.ErrNotPaired):
		if _, err := os.Stat(c.home.Database()); errors.Is(err, fs.ErrNotExist) {
			fix := "join your server: `remember join <code>`, with a code `remember pair` makes on it"
			// No server listens at a home whose socket does not fit: the install would refuse it.
			if c.home.CheckSocket() == nil {
				fix += "; or serve here: `remember install`"
			}
			return Warn("this machine is paired with no server, and keeps no memory of its own: its agents remember nothing", fix)
		}
		return OK("this machine is paired with no other server: its commands reach the server it runs")
	case errors.Is(err, client.ErrPairingExposed):
		return Fail(err.Error(), fmt.Sprintf("keep it to yourself: `chmod 600 %s` and `chmod 700 %s`, as their owner; or %s", file, dir, fixJoin))
	case errors.Is(err, client.ErrInvalidPairing), errors.Is(err, client.ErrUnsupportedMode):
		return Fail(err.Error(), fixJoin)
	case err != nil:
		return Fail(fmt.Sprintf("the pairing cannot be read: %v", err), "give "+file+" to its owner to read, or "+fixJoin)
	}
	finding := fmt.Sprintf("paired with %s as the machine %s", p.Server, p.Machine.Name)
	if !p.JoinedAt.IsZero() {
		finding += ", since " + p.JoinedAt.Local().Format("2 Jan 2006")
	}
	return OK(finding)
}
