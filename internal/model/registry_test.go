package model_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/model"
	kitconfig "github.com/hubloo/remember/pkg/kit/config"
)

// fakeModel is the model a fakeFactory made, which tells the spec it was made from.
type fakeModel struct {
	spec model.Spec
}

func (m fakeModel) Complete(context.Context, model.Request) (model.Response, error) {
	return model.Response{Text: m.spec.Model}, nil
}

// fakeFactory makes the fake models of its type, or fails with err.
type fakeFactory struct {
	kind string
	err  error
}

func (f fakeFactory) Type() string { return f.kind }

func (f fakeFactory) New(spec model.Spec) (model.Model, error) {
	if f.err != nil {
		return nil, f.err
	}
	return fakeModel{spec: spec}, nil
}

// settings are the settings of a provider as a configuration file writes them.
func settings(t *testing.T, yaml string) kitconfig.Settings {
	t.Helper()
	s, err := kitconfig.Parse[kitconfig.Settings]([]byte(yaml))
	require.NoError(t, err)
	return s
}

// providers are those of the documentation: claude-code for the models, with a base URL, and an
// embedder the registry does not read.
func providers(t *testing.T) config.Providers {
	t.Helper()
	return config.Providers{
		"claude": {Type: "claude-code", Settings: settings(t, "base_url: http://127.0.0.1:9\n")},
		"local":  {Type: "onnx"},
	}
}

// models are the roles of the documentation, both on claude.
func models() config.Models {
	return config.Models{
		Fast:   config.Role{Provider: "claude", Model: "haiku"},
		Strong: config.Role{Provider: "claude", Model: "sonnet"},
	}
}

// specOf is the spec m was made from, with the base URL its settings hold.
func specOf(t *testing.T, m model.Model) (model.Spec, string) {
	t.Helper()
	fake, ok := m.(fakeModel)
	require.True(t, ok, "the model is one of the fake factory")
	var s struct {
		BaseURL string `yaml:"base_url"`
	}
	require.NoError(t, fake.spec.Settings.Decode(&s))
	return fake.spec, s.BaseURL
}

func TestRegistryGivesTheModelOfEachRole(t *testing.T) {
	registry, err := model.NewRegistry(providers(t), models(), []model.Factory{fakeFactory{kind: "claude-code"}})
	require.NoError(t, err)

	fast, err := registry.Model(model.Fast)
	require.NoError(t, err)
	strong, err := registry.Model(model.Strong)
	require.NoError(t, err)

	spec, baseURL := specOf(t, fast)
	assert.Equal(t, "claude", spec.Provider)
	assert.Equal(t, "haiku", spec.Model)
	assert.Equal(t, model.EffortLow, spec.Effort)
	assert.Equal(t, "http://127.0.0.1:9", baseURL, "the factory gets the settings of the provider")
	spec, _ = specOf(t, strong)
	assert.Equal(t, "claude", spec.Provider)
	assert.Equal(t, "sonnet", spec.Model)
	assert.Equal(t, model.EffortMedium, spec.Effort)
}

func TestRegistryRunsEachRoleOnItsOwnProvider(t *testing.T) {
	p := providers(t)
	p["other"] = config.Provider{Type: "other-type"}
	m := models()
	m.Fast = config.Role{Provider: "other", Model: "small"}
	registry, err := model.NewRegistry(p, m, []model.Factory{fakeFactory{kind: "claude-code"}, fakeFactory{kind: "other-type"}})
	require.NoError(t, err)

	fast, err := registry.Model(model.Fast)

	require.NoError(t, err)
	spec, baseURL := specOf(t, fast)
	assert.Equal(t, "other", spec.Provider)
	assert.Equal(t, "small", spec.Model)
	assert.Empty(t, baseURL)
}

func TestRegistryRefusesAnUnknownRole(t *testing.T) {
	registry, err := model.NewRegistry(providers(t), models(), []model.Factory{fakeFactory{kind: "claude-code"}})
	require.NoError(t, err)

	_, err = registry.Model("medium")

	require.ErrorIs(t, err, model.ErrUnknownRole)
	assert.EqualError(t, err, `MODEL_UNKNOWN_ROLE: "medium"`)
}

func TestNewRegistryRefusesATypeNobodyRegistered(t *testing.T) {
	factories := []model.Factory{fakeFactory{kind: "zeta"}, fakeFactory{kind: "alpha"}}

	_, err := model.NewRegistry(providers(t), models(), factories)

	require.ErrorIs(t, err, model.ErrUnknownType)
	assert.EqualError(t, err,
		`MODEL_UNKNOWN_TYPE: the provider "claude" has the type "claude-code"; the known types are alpha, zeta`)
}

func TestNewRegistrySaysNoTypeIsKnownWithoutFactories(t *testing.T) {
	_, err := model.NewRegistry(providers(t), models(), nil)

	require.ErrorIs(t, err, model.ErrUnknownType)
	assert.Contains(t, err.Error(), "the known types are none")
}

func TestNewRegistryRefusesAConfigurationItCannotRun(t *testing.T) {
	tests := []struct {
		name   string
		change func(m *config.Models)
		says   string
	}{
		{
			name:   "a role without a provider",
			change: func(m *config.Models) { m.Strong = config.Role{Model: "sonnet"} },
			says:   `the role "strong" names no provider`,
		},
		{
			name:   "a role without a model",
			change: func(m *config.Models) { m.Fast = config.Role{Provider: "claude"} },
			says:   `the role "fast" names no model`,
		},
		{
			name:   "a provider the configuration does not declare",
			change: func(m *config.Models) { m.Fast = config.Role{Provider: "missing", Model: "haiku"} },
			says:   `the role "fast" names the provider "missing", which the configuration does not declare`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := models()
			tt.change(&m)

			_, err := model.NewRegistry(providers(t), m, []model.Factory{fakeFactory{kind: "claude-code"}})

			require.ErrorIs(t, err, model.ErrInvalidConfig)
			assert.Contains(t, err.Error(), tt.says)
		})
	}
}

func TestNewRegistryRefusesAModelItsFactoryCannotMake(t *testing.T) {
	refused := errors.New("refused")

	_, err := model.NewRegistry(providers(t), models(), []model.Factory{fakeFactory{kind: "claude-code", err: refused}})

	require.ErrorIs(t, err, refused)
	assert.Contains(t, err.Error(), `make the model of the role "fast"`)
}

func TestNewRegistryRefusesATypeRegisteredTwice(t *testing.T) {
	_, err := model.NewRegistry(providers(t), models(), []model.Factory{fakeFactory{kind: "claude-code"}, fakeFactory{kind: "claude-code"}})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `the type "claude-code" is registered twice`)
}
