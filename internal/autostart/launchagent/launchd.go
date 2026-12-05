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

// Job is how launchd holds a job in the session.
type Job struct {
	// Loaded tells whether the session holds the job.
	Loaded bool
	// Running tells whether its program runs, and PID is its process then.
	Running bool
	PID     int
}

// Launchd is launchd as it holds the jobs of the graphical session of one account.
type Launchd interface {
	// Load loads the job of label, defined by the property list at path, into the session, enabled
	// first: launchd never starts a job disabled once. A job that runs at load starts at once.
	Load(ctx context.Context, label, path string) error
	// Unload unloads the job of label from the session, which stops its program, and returns once
	// the session no longer holds it; a job the session does not hold is not an error.
	Unload(ctx context.Context, label string) error
	// Job says how the session holds the job of label.
	Job(ctx context.Context, label string) (Job, error)
}

// The exit statuses of launchctl for a job the session does not hold: print says 113, "Could not
// find service", and bootout 3, "No such process", or 113.
const (
	exitNotFound  = 113
	exitNoProcess = 3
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
	domain  string
	poll    time.Duration
	timeout time.Duration
}

// NewLaunchctl returns the Launchd of the graphical session of the account uid, driven by the
// launchctl at path.
func NewLaunchctl(path string, uid int) Launchd {
	return &launchctl{path: path, domain: "gui/" + strconv.Itoa(uid), poll: unloadPoll, timeout: unloadTimeout}
}

func (l *launchctl) target(label string) string {
	return l.domain + "/" + label
}

func (l *launchctl) Load(ctx context.Context, label, path string) error {
	if _, _, err := l.run(ctx, "enable", l.target(label)); err != nil {
		return err
	}
	if _, _, err := l.run(ctx, "bootstrap", l.domain, path); err != nil {
		return fmt.Errorf("%w (is the account logged in to the graphical session of the Mac?)", err)
	}
	return nil
}

func (l *launchctl) Unload(ctx context.Context, label string) error {
	_, code, err := l.run(ctx, "bootout", l.target(label))
	switch {
	case code == exitNoProcess || code == exitNotFound:
		return nil
	case err != nil && code != exitInProgress:
		return err
	}
	// bootout may return while the job is still stopping, and bootstrap refuses a label the session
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

// Job reads what launchctl print says of the job, whose own properties are indented once.
func (l *launchctl) Job(ctx context.Context, label string) (Job, error) {
	out, code, err := l.run(ctx, "print", l.target(label))
	if code == exitNotFound {
		return Job{}, nil
	}
	if err != nil {
		return Job{}, err
	}
	job := Job{Loaded: true}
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

// run runs launchctl with args, and returns what it printed on its stdout, its exit status, and an
// error that says what it printed on its stderr.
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
	return "", exit.ExitCode(), fmt.Errorf("launchctl %s failed with status %d: %s", args[0], exit.ExitCode(), said)
}
