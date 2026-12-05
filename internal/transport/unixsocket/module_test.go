package unixsocket_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/unixsocket"
)

func TestModuleProvidesTheSocketOfTheConfiguration(t *testing.T) {
	var tr transport.Transport
	fxtest.New(t,
		fx.Supply(unixsocket.Config{Path: "/tmp/r.sock"}),
		fx.Supply(fx.Annotate(mocks.NewMachines(t), fx.As(new(transport.Machines)))),
		unixsocket.Module,
		fx.Invoke(fx.Annotate(func(socket transport.Transport) { tr = socket }, fx.ParamTags(`name:"socket"`))),
	).RequireStart().RequireStop()

	assert.Equal(t, "unix:/tmp/r.sock", tr.Address())
}
