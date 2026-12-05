package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/config"
)

func TestModuleProvidesTheConfigurationOfTheServerAndItsParts(t *testing.T) {
	home := serverHome(t, "network:\n  mode: mtls\n  public_url: https://memory.example.com\n")
	var (
		server    config.Server
		gotHome   config.Home
		log       config.Log
		providers config.Providers
		models    config.Models
		embedding config.Embedding
		network   config.Network
	)

	fxtest.New(t, config.Module, fx.Populate(&server, &gotHome, &log, &providers, &models, &embedding, &network)).RequireStart().RequireStop()

	assert.Equal(t, home, server.Home)
	assert.Equal(t, server.Home, gotHome)
	assert.Equal(t, server.Log, log)
	assert.Equal(t, server.Providers, providers)
	assert.Equal(t, server.Models, models)
	assert.Equal(t, server.Embedding, embedding)
	assert.Equal(t, config.Network{Mode: config.NetworkMTLS, Address: ":7444", PublicURL: "https://memory.example.com"}, network)
}

func TestModuleFailsOnAConfigurationItRefuses(t *testing.T) {
	serverHome(t, "network:\n  mode: tls\n")
	var server config.Server

	app := fx.New(config.Module, fx.Populate(&server), fx.NopLogger)

	require.ErrorIs(t, app.Err(), config.ErrInvalidNetwork)
}
