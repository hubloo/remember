package https

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/download"
)

// Module provides the Downloads of the server, over https, into the folder Fx is given.
var Module = fx.Module("https", fx.Provide(func(folder download.Folder, log zerolog.Logger) (download.Downloads, error) {
	return NewDownloads(folder, log, Options{})
}))
