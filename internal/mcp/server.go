package mcp

import (
	"context"
	"fmt"
	"io"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/pkg/version"
)

// instructions tell the agent what the memory is for before it reads the description of a tool,
// which an agent may load only once it wants the tool.
const instructions = "The memory of the user: what every past session learned, on every machine. " +
	"Search it before you guess or ask; remember what a later session will need as soon as you learn it."

// Server answers the tools of the memory for one session of an agent.
type Server struct {
	memory  Memory
	project project.Project
	log     zerolog.Logger
	server  *sdk.Server
}

// NewServer returns the server of a session working in p, the project of its working folder. It
// logs what fails, never what it carries.
func NewServer(memory Memory, p project.Project, log zerolog.Logger) *Server {
	s := &Server{memory: memory, project: p, log: log}
	s.server = sdk.NewServer(&sdk.Implementation{Name: "remember", Version: version.Current().Version}, &sdk.ServerOptions{
		Instructions: instructions,
		// The agent gets no log of the server, which would carry what the tools carry.
		Capabilities: &sdk.ServerCapabilities{},
	})
	s.addSearch()
	s.addGet()
	s.addRemember()
	return s
}

// Run serves the agent over in and out, the standard input and output of `remember mcp`, until
// the agent closes in, which ends its session, or ctx is done.
func (s *Server) Run(ctx context.Context, in io.Reader, out io.Writer) error {
	return s.serve(ctx, &sdk.IOTransport{Reader: io.NopCloser(in), Writer: nopWriteCloser{out}})
}

// serve answers the agent on transport until the session or ctx ends, both of which are the end of
// the work of the server rather than a failure.
func (s *Server) serve(ctx context.Context, transport sdk.Transport) error {
	if err := s.server.Run(ctx, transport); err != nil && ctx.Err() == nil {
		return fmt.Errorf("serve the session: %w", err)
	}
	return nil
}

// nopWriteCloser leaves out open when the session ends: it belongs to the process.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
