package client_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/mcp"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestModuleProvidesTheClientTheAdministrationAndTheMemory(t *testing.T) {
	home := newHome(t)
	serveSocket(t, home, newMemoryServer().handler())
	var (
		c      client.Client
		admin  client.Admin
		memory mcp.Memory
	)

	fxtest.New(t,
		fx.Supply(home),
		fx.Provide(func() keystore.KeyStore { return machineKeys(home) }),
		client.Module,
		fx.Populate(&c, &admin, &memory),
	).RequireStart().RequireStop()

	_, err := c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})
	require.NoError(t, err)
	_, err = admin.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})
	require.NoError(t, err)
	done, err := memory.Remember(t.Context(), mcp.Fact{Statement: "The tests run with go test."})
	require.NoError(t, err)
	assert.NotZero(t, done.ID)
}

func TestModuleFailsOnAPairingItCannotRead(t *testing.T) {
	home := newHome(t)
	require.NoError(t, os.MkdirAll(home.ClientDir(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("{"), 0o600))

	app := fx.New(fx.NopLogger,
		fx.Supply(home),
		fx.Provide(func() keystore.KeyStore { return machineKeys(home) }),
		client.Module,
		fx.Invoke(func(client.Client) {}),
	)

	require.ErrorIs(t, app.Err(), client.ErrInvalidPairing)
}

func TestModuleNeedsTheHomeAndTheKeyOfTheMachine(t *testing.T) {
	for name, supplied := range map[string]fx.Option{
		"no home": fx.Provide(func() keystore.KeyStore { return machineKeys(newHome(t)) }),
		"no key":  fx.Supply(config.Home{Dir: "/tmp/remember-nowhere"}),
	} {
		app := fx.New(fx.NopLogger, supplied, client.Module, fx.Invoke(func(client.Client) {}))

		require.Error(t, app.Err(), name)
	}
}
