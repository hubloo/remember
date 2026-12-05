package launchagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Launchctl is the launchctl of macOS.
const Launchctl = "/bin/launchctl"

// Domain is a domain of launchd that holds the jobs of one account.
type Domain struct {
	// Name is how launchctl names it: gui/<uid> or user/<uid>.
	Name string
	// Background tells whether it is the background domain of the account, user/<uid>, which
	// exists without a graphical session: a headless Mac reached over ssh has no gui/<uid>.
	Background bool
}

// Job is how launchd holds a job in the domains of the account.
type Job struct {
	// Loaded tells whether a domain of the account holds the job, and Domain is that one then.
	Loaded bool
	Domain Domain
	// Running tells whether its program runs, and PID is its process then.
	Running bool
	PID     int
}

// Launchd is launchd as it holds the jobs of one account: in its graphical session, gui/<uid>,
// while it has one, or else in its background domain, user/<uid>.
type Launchd interface {
	// Domain returns the domain the jobs of the account load into: its graphical session when it
	// has one, or else its background domain.
	Domain(ctx context.Context) (Domain, error)
	// Load loads the job of label, defined by the property list at path, into domain, enabled
	// first: launchd never starts a job disabled once. A job that runs at load starts at once.
	Load(ctx context.Context, domain Domain, label, path string) error
	// Unload unloads the job of label from every domain of the account, which stops its program,
	// and returns once none holds it; a job no domain holds is not an error.
	Unload(ctx context.Context, label string) error
	// Job says how the domains of the account hold the job of label, the graphical one first.
	Job(ctx context.Context, label string) (Job, error)
}

// The exit statuses of launchctl for a job a domain does not hold: print says 113, "Could not
// find service", and bootout 3, "No such process", or 113. For gui/<uid> alone, both say 125,
// "Domain does not support specified action", when the account has no graphical session; in
// user/<uid>, which every account has, 125 is launchd refusing, and fails.
const (
	exitNotFound  = 113
	exitNoProcess = 3
	exitNoDomain  = 125
	// exitInProgress is bootout saying the job is still stopping.
	exitInProgress = 36
)

const (
	// unloadTimeout bounds the wait for a job to leave the session after bootout.
	unloadTimeout = 30 * time.Second
	// unloadPoll is how often the job is looked for while it leaves.
	unloadPoll = 100 * time.Millisecond
)

type launchctl struct {
	path    string
	gui     Domain
	user    Domain
	poll    time.Duration
	timeout time.Duration
}

// NewLaunchctl returns the Launchd of the account uid, driven by the launchctl at path.
func NewLaunchctl(path string, uid int) Launchd {
	return &launchctl{
		path:    path,
		gui:     Domain{Name: "gui/" + strconv.Itoa(uid)},
		user:    Domain{Name: "user/" + strconv.Itoa(uid), Background: true},
		poll:    unloadPoll,
		timeout: unloadTimeout,
	}
}

func target(domain Domain, label string) string {
	return domain.Name + "/" + label
}

func (l *launchctl) Domain(ctx context.Context) (Domain, error) {
	_, code, err := l.run(ctx, "print", l.gui.Name)
	switch {
	case code == exitNoDomain:
		return l.user, nil
	case err != nil:
		return Domain{}, err
	}
	return l.gui, nil
}

func (l *launchctl) Load(ctx context.Context, domain Domain, label, path string) error {
	if _, _, err := l.run(ctx, "enable", target(domain, label)); err != nil {
		return err
	}
	_, _, err := l.run(ctx, "bootstrap", domain.Name, path)
	return err
}

func (l *launchctl) Unload(ctx context.Context, label string) error {
	wait := false
	for _, domain := range []Domain{l.gui, l.user} {
		_, code, err := l.run(ctx, "bootout", target(domain, label))
		switch {
		case code == exitNoProcess || code == exitNotFound || noDomain(domain, code):
		case err != nil && code != exitInProgress:
			return err
		default:
			wait = true
		}
	}
	if !wait {
		return nil
	}
	// bootout may return while the job is still stopping, and bootstrap refuses a label the domain
	// still holds.
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()
	for {
		job, err := l.Job(ctx, label)
		switch {
		case err == nil && !job.Loaded:
			return nil
		case ctx.Err() != nil:
			return fmt.Errorf("the job %s is still loaded after bootout: %w", label, ctx.Err())
		case err != nil:
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the job %s is still loaded after bootout: %w", label, ctx.Err())
		case <-time.After(l.poll):
		}
	}
}

func (l *launchctl) Job(ctx context.Context, label string) (Job, error) {
	for _, domain := range []Domain{l.gui, l.user} {
		job, err := l.job(ctx, domain, label)
		if err != nil || job.Loaded {
			return job, err
		}
	}
	return Job{}, nil
}

// job reads what launchctl print says of the job in domain, whose own properties are indented
// once.
func (l *launchctl) job(ctx context.Context, domain Domain, label string) (Job, error) {
	out, code, err := l.run(ctx, "print", target(domain, label))
	if code == exitNotFound || noDomain(domain, code) {
		return Job{}, nil
	}
	if err != nil {
		return Job{}, err
	}
	job := Job{Loaded: true, Domain: domain}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if line == "\tstate = running" {
			job.Running = true
		}
		if pid, ok := strings.CutPrefix(line, "\tpid = "); ok {
			job.PID, _ = strconv.Atoi(pid)
		}
	}
	return job, nil
}

// noDomain tells whether launchctl exiting with code says the account has no domain, a graphical
// session it is not logged in to: no job is there then.
func noDomain(domain Domain, code int) bool {
	return code == exitNoDomain && !domain.Background
}

// run runs launchctl with args, and returns what it printed on its stdout, its exit status, and an
// error that says what it printed on its stderr, with the subcommand and the domain or the job it
// was run on.
func (l *launchctl) run(ctx context.Context, args ...string) (string, int, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, l.path, args...) //nolint:gosec // launchctl, with the arguments of a job
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.String(), 0, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return "", -1, fmt.Errorf("run launchctl %s: %w", args[0], err)
	}
	said := strings.Join(strings.Fields(stderr.String()), " ")
	return "", exit.ExitCode(), fmt.Errorf("launchctl %s failed with status %d: %s",
		strings.Join(args[:min(2, len(args))], " "), exit.ExitCode(), said)
}
