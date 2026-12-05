package https

import (
	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/download"
)

// Module provides the Downloads of the server, over https, into the folder Fx is given, telling
// the Fetches of the server, when it has some, how far each fetch stands.
var Module = fx.Module("https", fx.Provide(func(in params) (download.Downloads, error) {
	return NewDownloads(in.Folder, in.Log, Options{Fetches: in.Fetches})
}))

// params are what the downloads take from Fx.
type params struct {
	fx.In

	Folder  download.Folder
	Log     zerolog.Logger
	Fetches *download.Fetches `optional:"true"`
}
