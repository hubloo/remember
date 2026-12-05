package claudecode

import (
	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/secret"
)

// NewFactoryWith is NewFactory finding claude with locate, and starting it with the environment
// environ returns rather than the one of the process.
func NewFactoryWith(keys secret.Reader, log zerolog.Logger, locate func() (string, error), environ func() []string) model.Factory {
	return &factory{keys: keys, log: log, locate: locate, environ: environ}
}

// Locate is the claude the factories of NewFactory run.
func Locate() (string, error) {
	return locate()
}
