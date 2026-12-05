// Package onnx tells the doctor whether the server holds what the embedder of type onnx runs on:
// its model and ONNX Runtime, in the downloads folder of the server.
package onnx

import (
	"context"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/download"
	embeddingonnx "github.com/hubloo/remember/internal/embedding/onnx"
)

// Module gives the doctor the embedder of type onnx.
var Module = fx.Module("doctor.onnx", fx.Provide(doctor.AsEmbedder(NewEmbedder)))

// embedder verifies the files of the downloads folder of the server.
type embedder struct {
	folder download.Folder
}

// NewEmbedder returns the Embedder of type onnx of the server of home.
func NewEmbedder(home config.Home) doctor.Embedder {
	return embedder{folder: download.Folder(home.Downloads())}
}

func (embedder) Type() string { return embeddingonnx.Type }

func (e embedder) Verify(ctx context.Context, model string) error {
	return embeddingonnx.Verify(ctx, e.folder, model) //nolint:wrapcheck // Verify says which file
}
