package mtls_test

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/keystore"
	keystoremocks "github.com/hubloo/remember/internal/keystore/mocks"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/mtls"
)

func TestModuleProvidesTheNetwork(t *testing.T) {
	var network transport.Network
	fxtest.New(t,
		fx.Supply(mtls.Config{Address: "127.0.0.1:7444"}, zerolog.Nop()),
		fx.Supply(fx.Annotate(keystoremocks.NewKeyStore(t), fx.As(new(keystore.KeyStore)))),
		fx.Supply(fx.Annotate(mocks.NewMachines(t), fx.As(new(transport.Machines)))),
		mtls.Module,
		fx.Populate(&network),
	).RequireStart().RequireStop()

	assert.Equal(t, "mtls:127.0.0.1:7444", network.Address())
}
