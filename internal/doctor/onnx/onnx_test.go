package onnx_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/onnx"
	"github.com/hubloo/remember/internal/embedding"
)

func TestEmbedderVerifiesTheDownloadsOfTheServer(t *testing.T) {
	t.Parallel()
	e := onnx.NewEmbedder(config.Home{Dir: t.TempDir()})

	assert.Equal(t, "onnx", e.Type())
	require.ErrorIs(t, e.Verify(t.Context(), "bge-small"), embedding.ErrUnknownModel)
}

func TestModuleGivesTheEmbedderToTheDoctor(t *testing.T) {
	t.Parallel()
	var embedders []doctor.Embedder

	app := fx.New(fx.NopLogger, fx.Supply(config.Home{Dir: t.TempDir()}), onnx.Module,
		fx.Invoke(fx.Annotate(func(e []doctor.Embedder) { embedders = e }, fx.ParamTags(`group:"doctor.embedders"`))))

	require.NoError(t, app.Err())
	require.Len(t, embedders, 1)
	assert.Equal(t, "onnx", embedders[0].Type())
}
