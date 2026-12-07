package claudecode_test

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

func TestModuleRunsTheRolesOfTheDefaultConfiguration(t *testing.T) {
	var registry model.Registry
	app := fxtest.New(t,
		model.Module,
		claudecode.Module,
		fx.Supply(zerolog.Nop()),
		fx.Provide(func() secret.Reader { return secrettest.NewFake(nil) }),
		fx.Provide(func() credential.Source { return newPeople() }),
		fx.Supply(
			config.Home{Dir: t.TempDir()},
			config.Providers{"claude": {Type: claudecode.Type}},
			config.Models{
				Fast:   config.Role{Provider: "claude", Model: "haiku"},
				Strong: config.Role{Provider: "claude", Model: "sonnet"},
			},
		),
		fx.Populate(&registry),
	)
	app.RequireStart().RequireStop()

	for _, role := range model.Roles() {
		m, err := registry.Model(role)
		require.NoError(t, err)
		assert.NotNil(t, m)
	}
}
