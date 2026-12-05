package person_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/config"
	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/keystore"
	keystorefile "github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/person"
	personsqlite "github.com/hubloo/remember/internal/person/sqlite"
	"github.com/hubloo/remember/internal/recap"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
	"github.com/hubloo/remember/internal/transport"
)

// modules are the modules the people need, on a database in a folder of the test, with an owner
// ada and the network of network.
func modules(t *testing.T, network config.Network) fx.Option {
	t.Helper()
	return modulesOn(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), network)
}

// modulesOn are the modules the people need, on the database at path, with an owner ada and the
// network of network.
func modulesOn(path database.Path, network config.Network) fx.Option {
	return fx.Options(
		fx.Supply(
			path, zerolog.Nop(),
			person.Owner{Name: "ada", Machine: "server"}, network,
		),
		database.Module,
		storesqlite.Module,
		personsqlite.Module,
		person.Module,
	)
}

func TestModuleMakesTheOwnerBeforeTheTransportsServe(t *testing.T) {
	var served transport.Machine
	var pairing person.Pairing
	var directory person.Directory
	var names recap.Machines
	app := fxtest.New(t,
		modules(t, config.Network{Mode: config.NetworkOff, Address: ":7444"}),
		// A transport that serves the owner as soon as it starts.
		fx.Invoke(func(lc fx.Lifecycle, machines transport.Machines) {
			lc.Append(fx.StartHook(func(ctx context.Context) error {
				var err error
				served, err = machines.Local(ctx)
				return err
			}))
		}),
		fx.Populate(&pairing, &directory, &names),
	)

	app.RequireStart()
	defer app.RequireStop()

	assert.Positive(t, served.ID)
	listed, err := directory.List(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "ada", listed[0].Person.Name)
	assert.Equal(t, served.PersonID, listed[0].Person.ID)
	machineNames, err := names.Names(t.Context(), served.PersonID)
	require.NoError(t, err)
	assert.Equal(t, map[int64]string{served.ID: "server"}, machineNames)
	_, err = pairing.CreateCode(t.Context(), "")
	require.ErrorIs(t, err, person.ErrNetworkOff, "no key store needed while the network is off")
}

func TestModulePinsTheKeyOfTheServerInMTLS(t *testing.T) {
	var pairing person.Pairing
	var keys keystore.KeyStore
	dir := filepath.Join(t.TempDir(), "tls")
	app := fxtest.New(t,
		modules(t, config.Network{Mode: config.NetworkMTLS, Address: ":7444", PublicURL: publicURL}),
		fx.Provide(func() keystore.KeyStore { return keystorefile.New(dir) }),
		fx.Populate(&pairing, &keys),
	)
	app.RequireStart()
	defer app.RequireStop()

	issued, err := pairing.CreateCode(t.Context(), "")

	require.NoError(t, err)
	der, err := keys.PublicKey(t.Context())
	require.NoError(t, err)
	assert.Equal(t, transport.FingerprintOf(der).String(), decode(t, issued.Text).GetServerKeyId())
}

func TestModuleStopsTheStartOfAServerWhoseOwnerCannotBeMade(t *testing.T) {
	app := fx.New(fx.NopLogger,
		modules(t, config.Network{Mode: config.NetworkOff, Address: ":7444"}),
		fx.Decorate(func() person.Owner { return person.Owner{Name: "-ada", Machine: "server"} }),
	)

	err := app.Start(t.Context())

	require.ErrorIs(t, err, person.ErrInvalidArgument)
}

func TestModuleStopsAServerInMTLSWithoutTheKeyOfTheServer(t *testing.T) {
	app := fx.New(fx.NopLogger,
		modules(t, config.Network{Mode: config.NetworkMTLS, Address: ":7444", PublicURL: publicURL}),
	)

	require.ErrorContains(t, app.Err(), "the server has no key store")
}

func TestModuleWritesTheSightingsOfTheTransportsBeforeTheDatabaseCloses(t *testing.T) {
	path := database.Path(filepath.Join(t.TempDir(), "server", "remember.db"))
	off := config.Network{Mode: config.NetworkOff, Address: ":7444"}
	var sightings transport.Sightings
	var machines transport.Machines
	app := fxtest.New(t, modulesOn(path, off), fx.Populate(&sightings, &machines))
	app.RequireStart()
	local, err := machines.Local(t.Context())
	require.NoError(t, err)

	sightings.Seen(local)
	app.RequireStop()

	var directory person.Directory
	app = fxtest.New(t, modulesOn(path, off), fx.Populate(&directory))
	app.RequireStart()
	defer app.RequireStop()
	listed, err := directory.List(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Len(t, listed[0].Machines, 1)
	assert.Equal(t, local.ID, listed[0].Machines[0].ID)
	assert.False(t, listed[0].Machines[0].LastSeenAt.IsZero(), "the stop wrote the sighting that waited")
}
