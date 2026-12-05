package onnx

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/embedding"
)

// Module adds the Factory of type onnx to the embedding Registry.
var Module = fx.Module("onnx", fx.Provide(embedding.AsFactory(NewFactory)))
