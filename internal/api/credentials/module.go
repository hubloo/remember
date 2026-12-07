package credentials

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/secret"
)

// Module gives the API the routes of CredentialsService, which take the credential.Keeper of the
// server, and the codes of the credentials it refuses: those a machine gives as it is removed are
// refused as a request of no one the server knows. None of their sentences quotes a key or a base
// URL.
var Module = fx.Module("api.credentials",
	api.Routes(routes),
	api.Errors(
		api.ErrorCode{Err: credential.ErrUnknownAgent, Code: api.InvalidArgument},
		api.ErrorCode{Err: credential.ErrInvalidBaseURL, Code: api.InvalidArgument},
		api.ErrorCode{Err: credential.ErrBaseURLInClear, Code: api.InvalidArgument},
		api.ErrorCode{Err: credential.ErrBaseURLRefused, Code: api.BaseURLRefused},
		api.ErrorCode{Err: credential.ErrBaseURLUnresolved, Code: api.BaseURLUnresolved},
		api.ErrorCode{
			Err: credential.ErrMachineRemoved, Code: api.Unauthenticated,
			Message: "the machine was removed: the credentials it gave are not kept",
		},
		api.ErrorCode{Err: secret.ErrEmptyKey, Code: api.InvalidArgument, Message: "the key is empty"},
		api.ErrorCode{Err: secret.ErrInvalidKey, Code: api.InvalidArgument},
	),
)
