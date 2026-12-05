package embedding_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/internal/embedding/mocks"
	"github.com/hubloo/remember/pkg/kit/config"
)

func factory(t *testing.T, typ string) *mocks.Factory {
	t.Helper()
	f := mocks.NewFactory(t)
	f.EXPECT().Type().Return(typ).Maybe()
	return f
}

func TestRegistryMakesTheEmbedderOfAType(t *testing.T) {
	onnx := factory(t, "onnx")
	fake := embeddingtest.NewFake("bge-m3", 8)
	provider := embedding.Provider{Name: "local", Type: "onnx"}
	onnx.EXPECT().New(provider, "bge-m3").Return(fake, nil)
	registry, err := embedding.NewRegistry([]embedding.Factory{factory(t, "remote"), onnx})
	require.NoError(t, err)

	e, err := registry.New(provider, "bge-m3")
	require.NoError(t, err)
	assert.Same(t, fake, e)
	assert.Equal(t, []string{"onnx", "remote"}, registry.Types())
}

func TestRegistryRefusesAnUnknownType(t *testing.T) {
	registry, err := embedding.NewRegistry([]embedding.Factory{factory(t, "onnx")})
	require.NoError(t, err)

	_, err = registry.New(embedding.Provider{Name: "local", Type: "llama"}, "bge-m3")
	require.ErrorIs(t, err, embedding.ErrUnknownType)
	assert.Contains(t, err.Error(), `"llama"`)
	assert.Contains(t, err.Error(), "the known types are onnx")
}

func TestRegistrySaysWhichProviderFailed(t *testing.T) {
	onnx := factory(t, "onnx")
	onnx.EXPECT().New(embedding.Provider{Name: "local", Type: "onnx"}, "bge-x").Return(nil, embedding.ErrUnknownModel)
	registry, err := embedding.NewRegistry([]embedding.Factory{onnx})
	require.NoError(t, err)

	_, err = registry.New(embedding.Provider{Name: "local", Type: "onnx"}, "bge-x")
	require.ErrorIs(t, err, embedding.ErrUnknownModel)
	assert.Contains(t, err.Error(), "the provider local")
}

func TestRegistryRefusesTwoFactoriesOfOneType(t *testing.T) {
	_, err := embedding.NewRegistry([]embedding.Factory{factory(t, "onnx"), factory(t, "onnx")})
	require.Error(t, err)
}

func TestModuleGathersTheFactories(t *testing.T) {
	var registry embedding.Registry
	app := fxtest.New(t,
		embedding.Module,
		fx.Provide(embedding.AsFactory(func() *mocks.Factory { return factory(t, "onnx") })),
		fx.Populate(&registry),
	)
	app.RequireStart().RequireStop()
	assert.Equal(t, []string{"onnx"}, registry.Types())
}

// settings returns the settings of the provider written as yaml, laid out as a provider of
// config.yaml.
func settings(t *testing.T, yaml string) config.Settings {
	t.Helper()
	f, err := config.Parse[struct {
		Provider config.Typed `yaml:"provider"`
	}]([]byte("provider:\n" + yaml))
	require.NoError(t, err)
	return f.Provider.Settings
}

func TestDecodeSettings(t *testing.T) {
	var s struct {
		Threads int `yaml:"threads"`
	}
	require.NoError(t, embedding.Provider{Name: "local"}.DecodeSettings(&s))
	assert.Zero(t, s.Threads)

	decoded := embedding.Provider{Name: "local", Type: "onnx", Settings: settings(t, "  type: onnx\n  threads: 4\n")}
	require.NoError(t, decoded.DecodeSettings(&s))
	assert.Equal(t, 4, s.Threads)

	refused := embedding.Provider{Name: "local", Type: "onnx", Settings: settings(t, "  type: onnx\n  speed: 4\n")}
	err := refused.DecodeSettings(&s)
	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "the settings of the provider local")
	assert.Contains(t, err.Error(), "speed")
}
