package mcp

import "go.uber.org/fx"

// Module provides the Server of a session from what the command that serves it supplies: the
// Memory, which the client of the server implements, the project.Project of the folder of the
// session, and the logger.
var Module = fx.Module("mcp", fx.Provide(NewServer))
