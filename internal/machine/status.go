package machine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
	"github.com/hubloo/remember/pkg/version"
)

// statusBound is how long status waits for the server to answer.
const statusBound = 10 * time.Second

func statusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Tell which server this machine reaches, for whom, and whether it answers",
		Long: "Tell which server this machine reaches, for whom, and whether it answers: its version, and " +
			"whether it serves the api of this remember. Exits 4 when the server is unreachable.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			s, err := newStatus(cfg.Home)
			if err != nil {
				return err
			}
			failure := s.ask(cmd.Context())
			if err := s.write(cmd.OutOrStdout()); err != nil {
				return err
			}
			return failure
		},
	}
}

// status is what status tells, line by line.
type status struct {
	client client.Client
	// server names the server in what goes wrong.
	server string
	lines  [][2]string
}

// newStatus reads what this machine knows of its server: the pairing, or none.
func newStatus(home config.Home) (*status, error) {
	s := &status{server: localServer}
	p, err := client.ReadPairing(home.ClientDir())
	switch {
	case errors.Is(err, client.ErrNotPaired):
		s.add("server", "this machine, over "+home.Socket())
		s.add("paired", "with no server: acting for the owner of this one")
	case err != nil:
		return nil, serverError(err, "the server this machine is paired with")
	default:
		s.server = "the server at " + shown(p.Server)
		s.add("server", shown(p.Server))
		s.add("paired", fmt.Sprintf("as %s, for %s", shown(p.Machine.Name), shown(p.Person.Name)))
	}
	c, err := client.New(home, file.New(home.ClientDir()))
	if err != nil {
		return nil, serverError(err, s.server)
	}
	s.client = c
	return s, nil
}

// ask asks the server for its version, and returns why the command fails when it does not answer
// or serves another api.
func (s *status) ask(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, statusBound)
	defer cancel()
	v, err := s.client.GetVersion(ctx, &rememberv1.GetVersionRequest{})
	if err != nil {
		s.add("answers", "no: "+why(err))
		return serverError(err, s.server)
	}
	running := "remember " + cli.Describe(version.Build{Version: shown(v.GetVersion()), Commit: shown(v.GetCommit()), Go: shown(v.GetGo())})
	apis := make([]string, 0, len(v.GetApiVersions()))
	for _, api := range v.GetApiVersions() {
		apis = append(apis, shown(api))
	}
	if !slices.Contains(v.GetApiVersions(), client.APIVersion) {
		s.add("answers", fmt.Sprintf("%s, api %s, not the %s of this remember", running, strings.Join(apis, ", "), client.APIVersion))
		return fmt.Errorf("%w: %s serves the api %s, and this remember speaks %s: update the older one",
			client.ErrIncompatibleAPI, s.server, strings.Join(apis, ", "), client.APIVersion)
	}
	s.add("answers", fmt.Sprintf("%s, api %s", running, strings.Join(apis, ", ")))
	return nil
}

// why says in a few words why the server did not answer.
func why(err error) string {
	switch {
	case errors.Is(err, client.ErrUnreachable):
		return "unreachable"
	case errors.Is(err, client.ErrUnauthenticated):
		return "it does not know this machine"
	case errors.Is(err, transport.ErrUnpinnedServer):
		return "it does not hold the key this machine pinned"
	}
	return "it failed"
}

func (s *status) add(label, value string) {
	s.lines = append(s.lines, [2]string{label, value})
}

func (s *status) write(w io.Writer) error {
	for _, line := range s.lines {
		if err := say(w, "%-8s %s\n", line[0], line[1]); err != nil {
			return err
		}
	}
	return nil
}
