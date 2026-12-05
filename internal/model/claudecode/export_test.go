package claudecode

import (
	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/secret"
)

// NewFactoryWith is NewFactory finding claude with locate, and starting it with the environment
// environ returns rather than the one of the process.
func NewFactoryWith(home config.Home, keys secret.Reader, log zerolog.Logger, locate func() (string, error),
	environ func() []string,
) model.Factory {
	return &factory{dir: callsDir(home), keys: keys, log: log, locate: locate, environ: environ}
}

// Locate is the claude the factories of NewFactory run.
func Locate() (string, error) {
	return locate()
}

// FirstExecutable is the first of locations that is an executable file, those that are not
// absolute under home.
func FirstExecutable(home string, locations []string) (string, error) {
	return firstExecutable(home, locations)
}
