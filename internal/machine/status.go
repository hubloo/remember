package machine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/rs/zerolog"
	"github.com/spf13/cobra"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
	"github.com/hubloo/remember/pkg/version"
)

const (
	// statusBound is how long status waits for the server to answer.
	statusBound = 10 * time.Second
	// hostBound is how long status --json waits for it: a host asks before it starts a session,
	// which waits for the answer.
	hostBound = 3 * time.Second
	// localBound is how long status --json --local waits to count the queues: their writers hold
	// their lock for the few milliseconds of a file, and a host that asks before it starts a session
	// waits for the answer.
	localBound = 500 * time.Millisecond
)

func statusCommand() *cobra.Command {
	var asJSON, local bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Tell which server this machine reaches, for whom, whether it answers, and what waits for it",
		Long: "Tell which server this machine reaches, for whom, and whether it answers: its version, " +
			"whether it serves the api of this remember, and whose credentials the calls of a model it makes for " +
			"your work run with; then what the hooks of the agent have not sent it yet. " +
			"Exits 4 when the server is unreachable. --json prints one JSON object for a program instead, " +
			"and exits 0 whatever the server answers. --local reads only what this machine holds, its pairing, " +
			"its key and its queues, and asks no server: it tells nothing the server would answer, and takes no --timeout.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if local && cmd.Flags().Changed("timeout") {
				return refuse("status --local asks no server, and takes no --timeout")
			}
			if !cmd.Flags().Changed("timeout") && !asJSON {
				timeout = statusBound
			}
			if timeout <= 0 {
				return refuse("the --timeout of status is a duration above zero, such as 3s")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if asJSON {
				if local {
					timeout = localBound
				}
				return writeHostStatus(cmd.Context(), cmd.OutOrStdout(), cfg.Home, timeout, local)
			}
			s, err := newStatus(cmd.Context(), cfg.Home, local)
			if err != nil {
				return err
			}
			var failure error
			if !local {
				failure = s.ask(cmd.Context(), timeout)
			}
			// What waits is told even when the server does not answer: it is when it matters.
			unread := s.count(cmd.Context(), files.New(cfg.Home.Queue(), 0, zerolog.Nop()))
			if err := s.write(cmd.OutOrStdout()); err != nil {
				return err
			}
			if failure != nil {
				return failure
			}
			return unread
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print one JSON object for a program, and exit 0 whatever the server answers")
	cmd.Flags().BoolVar(&local, "local", false, "Read only what this machine holds, and ask no server")
	cmd.Flags().DurationVar(&timeout, "timeout", hostBound, "How long to wait for the server; 10s without --json unless given; refused with --local")
	return cmd
}

// status is what status tells, line by line.
type status struct {
	client client.Client
	// server names the server in what goes wrong.
	server string
	lines  [][2]string
}

// newStatus reads what this machine knows of its server: the pairing, or none; and, unless local,
// makes the client that asks it. Local reads the key of a pairing instead, which the client reads
// at its first call.
func newStatus(ctx context.Context, home config.Home, local bool) (*status, error) {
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
		if local {
			if err := s.readKey(ctx, home); err != nil {
				return nil, err
			}
		}
	}
	if local {
		return s, nil
	}
	c, err := client.New(home, file.New(home.ClientDir()))
	if err != nil {
		return nil, serverError(err, s.server)
	}
	s.client = c
	return s, nil
}

// readKey reads the key of the machine as keyLost does, and tells a key the machine lost.
func (s *status) readKey(ctx context.Context, home config.Home) error {
	lost, err := keyLost(ctx, home)
	if lost {
		s.add("key", "gone: join the server again with `remember join <code>`")
	}
	return err
}

// ask asks the server for its version within timeout, and returns why the command fails when it
// does not answer or serves another api.
func (s *status) ask(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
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
	s.credentials(ctx)
	return nil
}

// credentials tells whose credentials the calls of a model the server makes for the person run
// with, and when and why theirs fail. A server older than the credentials, which does not know
// their route, gets no line: its calls run with its own.
func (s *status) credentials(ctx context.Context) {
	listed, err := s.client.ListCredentials(ctx, &rememberv1.ListCredentialsRequest{})
	switch {
	case errors.Is(err, client.ErrNotFound):
		return
	case err != nil:
		s.add("credentials", "unknown: "+why(err))
		return
	}
	parts := make([]string, 0, len(listed.GetCredentials()))
	for _, c := range listed.GetCredentials() {
		agent := shown(c.GetType())
		whose := whoseCredentials(c)
		if c.GetFailure() != "" {
			whose += fmt.Sprintf(": your work waits until they work again, or until you give them again, or others, "+
				"with remember credentials set %s", agent)
		}
		parts = append(parts, agent+": "+whose)
	}
	if len(parts) > 0 {
		s.add("credentials", strings.Join(parts, "; "))
	}
}

// count tells what waits in the queues of the sessions of this machine, and returns why the queues
// cannot be read, a problem of the machine.
func (s *status) count(ctx context.Context, queue capture.Queue) error {
	records, sessions, err := waiting(ctx, queue)
	switch {
	case err != nil:
		s.add("queued", "unknown: the queues cannot be read")
		return &cli.ExitError{Code: cli.ExitMachine, Err: err}
	case records == 0:
		s.add("queued", "nothing")
	default:
		s.add("queued", fmt.Sprintf("%d records of %d sessions wait for the server", records, sessions))
	}
	return nil
}

// waiting counts the records the queues of the sessions of this machine hold, and the sessions
// they are of: what the hooks of the agent have not sent the server yet.
func waiting(ctx context.Context, queue capture.Queue) (records, sessions int, err error) {
	all, err := queue.Sessions(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("read the queues of the sessions: %w", err)
	}
	for _, session := range all {
		batch, err := queue.Pending(ctx, session)
		if err != nil {
			return 0, 0, fmt.Errorf("read the queues of the sessions: %w", err)
		}
		records += len(batch.Records)
	}
	return records, len(all), nil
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

// labelWidth is the width of the shortest column of the labels: the values of status line up after
// the longest of them.
const labelWidth = 8

func (s *status) write(w io.Writer) error {
	width := labelWidth
	for _, line := range s.lines {
		width = max(width, len(line[0]))
	}
	for _, line := range s.lines {
		if err := say(w, "%-*s %s\n", width, line[0], line[1]); err != nil {
			return err
		}
	}
	return nil
}

// The problems status --json names, which a host reads: they never change their names.
const (
	// problemNotPaired is a home without a pairing this remember reads, or whose server no longer
	// knows the machine of its pairing, or whose machine lost its key: the person joins, or joins
	// again, which replaces the pairing.
	problemNotPaired = "NOT_PAIRED"
	// problemUnreachable is a server that gives no version within the deadline: nothing reached
	// it, it failed, or what answers at its address does not hold the key the pairing pinned.
	problemUnreachable = "UNREACHABLE"
	// problemIncompatible is a server that serves no version of the api this remember speaks, or
	// that this remember reaches in no mode it speaks.
	problemIncompatible = "INCOMPATIBLE"
	// problemCredentialsRefused is credentials the person gave the server that its provider refused:
	// the work of the person waits until they work again, or the person gives them again.
	problemCredentialsRefused = "CREDENTIALS_REFUSED"
	// problemCredentialsFailing is credentials the person gave the server that fail otherwise, the
	// code of their failure in credentials_failure: the work of the person waits alike.
	problemCredentialsFailing = "CREDENTIALS_FAILING"
)

// Whose credentials the calls of a model for the work of the person run with, per type of agent, as
// status --json names them: they never change their names.
const (
	// credentialsOwn is the credentials the person gave the server.
	credentialsOwn = "own"
	// credentialsServer is the server's own.
	credentialsServer = "server"
)

// serverLimit bounds the address of the server status --json gives, in characters, as shownLimit
// bounds the names and the versions it gives.
const serverLimit = 256

// hostStatus is what status --json prints for a host, one object whatever the state of the server,
// the fields that do not apply left out. Its names never change: a host reads them.
type hostStatus struct {
	// Version is the version of this remember.
	Version string `json:"version"`
	// Paired says whether the home holds a pairing this remember reads; Server, Person and Machine
	// are what it holds.
	Paired  bool   `json:"paired"`
	Server  string `json:"server,omitempty"`
	Person  string `json:"person,omitempty"`
	Machine string `json:"machine,omitempty"`
	// Answers says whether the server gave its version within the deadline, asked only with a
	// pairing and never with --local; ServerVersion and API are that version and the versions of
	// the api it serves, as its header Remember-Api-Versions lists them.
	Answers       *bool  `json:"answers,omitempty"`
	ServerVersion string `json:"server_version,omitempty"`
	API           string `json:"api,omitempty"`
	// Queued is how many records wait in the queues of the sessions for the server; none when
	// they were not counted within the deadline.
	Queued *int `json:"queued,omitempty"`
	// Credentials are, per type of agent, whose credentials the calls of a model the server makes
	// for the person run with: credentialsOwn or credentialsServer. None when the server did not
	// tell, such as a server that does not answer, or one older than the credentials.
	Credentials map[string]string `json:"credentials,omitempty"`
	// CredentialsFailure is, per type of agent whose credentials of the person fail, why, as the
	// server names it (REFUSED, UNREACHABLE, MODEL_NOT_FOUND, TIMEOUT, UNSEALABLE, UNRESOLVED,
	// BASE_URL_REFUSED); none when none fail.
	CredentialsFailure map[string]string `json:"credentials_failure,omitempty"`
	// Problem is what keeps Remember from working for the person of the home, empty for nothing.
	Problem string `json:"problem"`
}

// writeHostStatus tells a host how Remember stands for the person whose home it is: the pairing of
// the home, whether its server gives its version, and what waits for it, both within timeout. A
// home without a pairing asks no server: its person has not joined one from this machine. Local
// asks none either, timeout bounding the count of the queues alone: a host that decides from the
// home whether to plug Remember into a session need not wait for a server the hooks work without,
// queuing for it and starting with the recap the machine keeps. Whatever the server answers, it
// prints the status and succeeds; a home it cannot read fails it, as it fails status. It writes
// nothing: the key of the machine is read alone.
func writeHostStatus(ctx context.Context, w io.Writer, home config.Home, timeout time.Duration, local bool) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The queues are counted beside the question, which may take the whole deadline: what waits
	// matters most when the server does not answer.
	counts := make(chan counted, 1)
	go func() {
		records, _, err := waiting(ctx, files.New(home.Queue(), 0, zerolog.Nop()))
		counts <- counted{records: records, err: err}
	}()
	s := hostStatus{Version: version.Current().Version}
	if err := s.read(ctx, home, local); err != nil {
		return err
	}
	queued, err := queuedWithin(ctx, counts)
	if err != nil {
		return &cli.ExitError{Code: cli.ExitMachine, Err: err}
	}
	s.Queued = queued
	return writeJSON(w, s, false)
}

// read reads the pairing of home and, unless local, asks its server for its version.
func (s *hostStatus) read(ctx context.Context, home config.Home, local bool) error {
	p, err := client.ReadPairing(home.ClientDir())
	switch {
	case errors.Is(err, client.ErrNotPaired), errors.Is(err, client.ErrInvalidPairing):
		// The next join replaces a pairing this remember cannot read, as it makes a missing one.
		s.Problem = problemNotPaired
		return nil
	case errors.Is(err, client.ErrUnsupportedMode):
		s.Paired = true
		s.Problem = problemIncompatible
		return nil
	case err != nil:
		return serverError(err, "the server this machine is paired with")
	}
	s.Paired = true
	s.Server, s.Person, s.Machine = clean(p.Server, serverLimit), clean(p.Person.Name, shownLimit), clean(p.Machine.Name, shownLimit)
	server := "the server at " + shown(p.Server)
	if local {
		lost, err := keyLost(ctx, home)
		if lost {
			s.Problem = problemNotPaired
		}
		return err
	}
	c, err := client.New(home, file.NewReadOnly(home.ClientDir()))
	if err != nil {
		return serverError(err, server)
	}
	return s.ask(ctx, c, server)
}

// keyLost reads the key of the machine of home as a call to the server reads it before it dials,
// without ever making one, and tells whether the machine lost it: nothing but a join makes it
// again. A key it cannot read, such as one others can read, is a problem of the machine, which
// fails status.
func keyLost(ctx context.Context, home config.Home) (bool, error) {
	_, err := file.NewReadOnly(home.ClientDir()).Certificate(ctx)
	switch {
	case errors.Is(err, keystore.ErrNoKey):
		return true, nil
	case err != nil:
		return false, &cli.ExitError{Code: cli.ExitMachine, Err: fmt.Errorf("read the certificate of this machine: %w", err)}
	}
	return false, nil
}

// ask asks the server for its version, and names what keeps the machine from it. A problem of the
// machine itself, such as a key others can read, fails the command, as it fails status.
func (s *hostStatus) ask(ctx context.Context, c client.Client, server string) error {
	v, err := c.GetVersion(ctx, &rememberv1.GetVersionRequest{})
	if err != nil && isMachineError(err) {
		return serverError(err, server)
	}
	answers := err == nil
	s.Answers = &answers
	switch {
	case errors.Is(err, keystore.ErrNoKey):
		// The machine lost its key, which nothing makes again but a join.
		s.Problem = problemNotPaired
	case errors.Is(err, client.ErrUnauthenticated):
		// The server removed the machine, whose key never pairs again: the person joins again, as
		// from a home without a pairing.
		s.Problem = problemNotPaired
	case err != nil:
		s.Problem = problemUnreachable
	default:
		s.ServerVersion = clean(v.GetVersion(), shownLimit)
		s.API = clean(strings.Join(v.GetApiVersions(), ", "), shownLimit)
		if !slices.Contains(v.GetApiVersions(), client.APIVersion) {
			s.Problem = problemIncompatible
			return nil
		}
		s.credentials(ctx, c)
	}
	return nil
}

// credentials asks the server whose credentials the calls of a model for the person run with,
// within what is left of the deadline, and names a failure of theirs as the problem: a refusal of
// the provider before any other failure. A server that does not tell leaves them out.
func (s *hostStatus) credentials(ctx context.Context, c client.Client) {
	listed, err := c.ListCredentials(ctx, &rememberv1.ListCredentialsRequest{})
	if err != nil {
		return
	}
	for _, status := range listed.GetCredentials() {
		if s.Credentials == nil {
			s.Credentials = map[string]string{}
		}
		agent := clean(status.GetType(), shownLimit)
		whose := credentialsServer
		if status.GetOwn() {
			whose = credentialsOwn
		}
		s.Credentials[agent] = whose
		if !status.GetOwn() || status.GetFailure() == "" {
			continue
		}
		if s.CredentialsFailure == nil {
			s.CredentialsFailure = map[string]string{}
		}
		s.CredentialsFailure[agent] = clean(status.GetFailure(), shownLimit)
		if status.GetFailure() == failureRefused {
			s.Problem = problemCredentialsRefused
		} else if s.Problem != problemCredentialsRefused {
			s.Problem = problemCredentialsFailing
		}
	}
}

// counted is what the count of the queues gave.
type counted struct {
	records int
	err     error
}

// queuedWithin returns how many records the count of the queues found before ctx ended; none when
// it did not end in time.
func queuedWithin(ctx context.Context, counts <-chan counted) (*int, error) {
	var c counted
	select {
	case c = <-counts:
	case <-ctx.Done():
		// A count done by then counts, though the question took the whole deadline.
		select {
		case c = <-counts:
		default:
			return nil, nil
		}
	}
	switch {
	case c.err == nil:
		return &c.records, nil
	case errors.Is(c.err, context.DeadlineExceeded), errors.Is(c.err, context.Canceled):
		return nil, nil
	}
	return nil, c.err
}

// clean is a text of the server or of a pairing as status --json gives it: without the control
// and the format characters, which could drive a terminal or turn what it shows around (an
// override of the direction of the text), and cut past limit characters.
func clean(text string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == limit {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
