package doctor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"syscall"

	"github.com/hubloo/remember/internal/config"
)

// fixLongHome is how a home whose socket does not fit reaches a server.
const fixLongHome = "set REMEMBER_HOME to a shorter path, or join a server over the network"

// runningCheck tells whether the server of this machine listens on its socket.
type runningCheck struct {
	home config.Home
}

// NewRunningCheck returns the check that the server of home listens on its socket.
func NewRunningCheck(home config.Home) Check {
	return runningCheck{home: home}
}

func (runningCheck) Name() string { return "running" }

func (c runningCheck) Run(ctx context.Context) Result {
	if err := c.home.CheckSocket(); err != nil {
		return Fail(err.Error(), fixLongHome)
	}
	socket := c.home.Socket()
	fix := "start it with your session: `remember install`, or run `remember serve`; its log is " + c.home.ServerLog()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Fail("the server does not run: nothing listens on "+socket, fix)
	case errors.Is(err, syscall.ECONNREFUSED):
		return Fail("the server does not run: it stopped and left its socket "+socket, fix)
	case err != nil:
		return Fail(fmt.Sprintf("the socket of the server cannot be reached: %v", err), fix)
	}
	_ = conn.Close()
	return OK("the server listens on " + socket)
}
