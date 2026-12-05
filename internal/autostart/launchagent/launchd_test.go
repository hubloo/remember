package launchagent_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/autostart"
	"github.com/hubloo/remember/internal/autostart/autostarttest"
	"github.com/hubloo/remember/internal/autostart/launchagent"
)

// fakeLaunchctl is a launchctl that logs its arguments to calls, prints the file named after its
// subcommand with .out, and exits with the next status of the file named after it with .codes,
// the last one over and over, 0 without the file; any other status comes with a line on its
// stderr. With a file headless, it answers 125 for the graphical session, gui/, as launchctl does
// for an account without one. Each of those files is in the folder of the link it is run through.
const fakeLaunchctl = `#!/bin/sh
dir="$(dirname "$0")"
echo "$*" >>"$dir/calls"
if [ -f "$dir/headless" ]; then
  case "$*" in
  *gui/*)
    echo "Domain does not support specified action" >&2
    exit 125
    ;;
  esac
fi
codes="$dir/$1.codes"
code=0
if [ -f "$codes" ]; then
  code="$(head -n 1 "$codes")"
  if [ "$(wc -l <"$codes")" -gt 1 ]; then
    tail -n +2 "$codes" >"$codes.next" && mv "$codes.next" "$codes"
  fi
fi
if [ "$code" = 0 ]; then
  [ -f "$dir/$1.out" ] && cat "$dir/$1.out"
else
  echo "launchctl $1 refused with $code" >&2
fi
exit "$code"
`

// printed is what launchctl print says of a job whose program runs.
const printed = `gui/501/io.github.hubloo.remember = {
	active count = 1
	path = /Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist
	type = LaunchAgent
	state = running

	program = /Users/you/go/bin/remember
	arguments = {
		/Users/you/go/bin/remember
		serve
	}

	pid = 4242
	last exit code = (never exited)

	resource coalition = {
		state = active
	}
}
`

// sharedLaunchctl is the fake launchctl every rig links to: macOS checks a new executable the
// first time it runs, which takes far longer than running it again.
var sharedLaunchctl string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "launchctl")
	if err == nil {
		sharedLaunchctl = filepath.Join(dir, "launchctl")
		err = os.WriteFile(sharedLaunchctl, []byte(fakeLaunchctl), 0o700) //nolint:gosec // an executable
	}
	if err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type rig struct {
	bin     string
	launchd launchagent.Launchd
}

// newRig returns a Launchd driving a launchctl of its own, which gives up waiting for a job to
// leave after timeout.
func newRig(t *testing.T, timeout time.Duration) *rig {
	t.Helper()
	r := &rig{bin: t.TempDir()}
	path := filepath.Join(r.bin, "launchctl")
	require.NoError(t, os.Symlink(sharedLaunchctl, path))
	r.launchd = launchagent.NewLaunchctlWithin(path, 501, time.Millisecond, timeout)
	return r
}

// answers makes launchctl exit with codes for its subcommand, one per call.
func (r *rig) answers(t *testing.T, subcommand string, codes ...string) {
	t.Helper()
	data := []byte(strings.Join(codes, "\n") + "\n")
	require.NoError(t, os.WriteFile(filepath.Join(r.bin, subcommand+".codes"), data, 0o600))
}

// headless makes launchctl answer as on a Mac whose account has no graphical session.
func (r *rig) headless(t *testing.T) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(r.bin, "headless"), nil, 0o600))
}

// prints makes launchctl print say out of a job when it succeeds.
func (r *rig) prints(t *testing.T, out string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(r.bin, "print.out"), []byte(out), 0o600))
}

func (r *rig) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.bin, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const (
	label   = "io.github.hubloo.remember"
	target  = "gui/501/io.github.hubloo.remember"
	inUser  = "user/501/io.github.hubloo.remember"
	defined = "/Users/you/Library/LaunchAgents/io.github.hubloo.remember.plist"
)

func TestDomainIsTheGraphicalSessionWhileTheAccountHasOne(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)

	domain, err := r.launchd.Domain(t.Context())

	require.NoError(t, err)
	assert.Equal(t, gui, domain)
	assert.Equal(t, []string{"print gui/501"}, r.calls(t))
}

func TestDomainIsTheBackgroundOneOfAnAccountWithoutAScreen(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.headless(t)

	domain, err := r.launchd.Domain(t.Context())

	require.NoError(t, err)
	assert.Equal(t, user, domain)
}

func TestDomainFailsWhenLaunchctlFails(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "1")

	_, err := r.launchd.Domain(t.Context())

	require.ErrorContains(t, err, "launchctl print gui/501 failed with status 1")
}

func TestLoadEnablesThenBootstrapsTheJob(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)

	require.NoError(t, r.launchd.Load(t.Context(), gui, label, defined))

	assert.Equal(t, []string{"enable " + target, "bootstrap gui/501 " + defined}, r.calls(t))
}

func TestLoadBootstrapsTheJobInTheBackgroundDomain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.headless(t)

	require.NoError(t, r.launchd.Load(t.Context(), user, label, defined))

	assert.Equal(t, []string{"enable " + inUser, "bootstrap user/501 " + defined}, r.calls(t))
}

func TestLoadFailsWhenTheJobCannotBeEnabled(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "enable", "1")

	err := r.launchd.Load(t.Context(), gui, label, defined)

	require.ErrorContains(t, err, "launchctl enable "+target+" failed with status 1: launchctl enable refused with 1")
	assert.Equal(t, []string{"enable " + target}, r.calls(t), "nothing is bootstrapped")
}

func TestLoadFailsWhenTheJobCannotBeBootstrapped(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "bootstrap", "5")

	err := r.launchd.Load(t.Context(), gui, label, defined)

	require.ErrorContains(t, err, "launchctl bootstrap gui/501 failed with status 5: launchctl bootstrap refused with 5")
}

func TestUnloadBootsOutTheJobAndWaitsUntilItLeaves(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "0", "0", "113")

	require.NoError(t, r.launchd.Unload(t.Context(), label))

	assert.Equal(t, []string{
		"bootout " + target, "bootout " + inUser, "print " + target, "print " + target, "print " + target, "print " + inUser,
	}, r.calls(t))
}

func TestUnloadBootsOutTheJobOfAnAccountWithoutAScreen(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.headless(t)
	r.answers(t, "print", "0", "113")

	require.NoError(t, r.launchd.Unload(t.Context(), label))

	assert.Equal(t, []string{
		"bootout " + target, "bootout " + inUser, "print " + target, "print " + inUser, "print " + target, "print " + inUser,
	}, r.calls(t))
}

func TestUnloadWaitsForAJobStillStopping(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "bootout", "36")
	r.answers(t, "print", "0", "113")

	require.NoError(t, r.launchd.Unload(t.Context(), label))

	assert.Equal(t, []string{"bootout " + target, "bootout " + inUser, "print " + target, "print " + target, "print " + inUser}, r.calls(t))
}

func TestUnloadOfAJobTheSessionDoesNotHold(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		code     string
		headless bool
	}{
		"no process":              {code: "3"},
		"not found":               {code: "113"},
		"no graphical session":    {code: "113", headless: true},
		"no process nor a screen": {code: "3", headless: true},
	} {
		r := newRig(t, time.Minute)
		r.answers(t, "bootout", tc.code)
		if tc.headless {
			r.headless(t)
		}

		require.NoError(t, r.launchd.Unload(t.Context(), label), name)

		assert.Equal(t, []string{"bootout " + target, "bootout " + inUser}, r.calls(t), "nothing to wait for: %s", name)
	}
}

func TestUnloadFailsWhenLaunchdRefusesTheBackgroundDomain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "bootout", "113", "125")

	err := r.launchd.Unload(t.Context(), label)

	require.ErrorContains(t, err, "launchctl bootout "+inUser+" failed with status 125", "every account has its background domain")
}

func TestUnloadWaitsUntilNeitherDomainHoldsTheJob(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "0", "113", "0", "113", "113")

	require.NoError(t, r.launchd.Unload(t.Context(), label))

	assert.Equal(t, []string{
		"bootout " + target, "bootout " + inUser,
		"print " + target, "print " + target, "print " + inUser, "print " + target, "print " + inUser,
	}, r.calls(t))
}

func TestUnloadFailsWhenBootoutFails(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "bootout", "1")

	require.ErrorContains(t, r.launchd.Unload(t.Context(), label), "launchctl bootout "+target+" failed with status 1")
}

func TestUnloadFailsWhenTheJobCannotBeLookedFor(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "1")

	require.ErrorContains(t, r.launchd.Unload(t.Context(), label), "launchctl print "+target+" failed with status 1")
}

func TestUnloadGivesUpOnAJobThatStaysLoaded(t *testing.T) {
	t.Parallel()
	r := newRig(t, 50*time.Millisecond)

	err := r.launchd.Unload(t.Context(), label)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "the job "+label+" is still loaded after bootout")
}

func TestUnloadStopsWaitingWhenAskedTo(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := r.launchd.Unload(ctx, label)

	require.Error(t, err)
	assert.Empty(t, r.calls(t), "launchctl never runs")
}

func TestJobReadsWhatLaunchctlPrints(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.prints(t, printed)

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, launchagent.Job{Loaded: true, Domain: gui, Running: true, PID: 4242}, job)
	assert.Equal(t, []string{"print " + target}, r.calls(t))
}

func TestJobInTheBackgroundDomain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "113", "0")
	r.prints(t, printed)

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, launchagent.Job{Loaded: true, Domain: user, Running: true, PID: 4242}, job)
	assert.Equal(t, []string{"print " + target, "print " + inUser}, r.calls(t))
}

func TestJobOfAnAccountWithoutAScreen(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.headless(t)
	r.prints(t, printed)

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, launchagent.Job{Loaded: true, Domain: user, Running: true, PID: 4242}, job)
}

func TestJobOfAJobWaitingToStartAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.prints(t, strings.NewReplacer("state = running", "state = not running", "\tpid = 4242\n", "").Replace(printed))

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, launchagent.Job{Loaded: true, Domain: gui}, job)
}

func TestJobOfAJobTheSessionDoesNotHold(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "113")

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, launchagent.Job{}, job)
	assert.Equal(t, []string{"print " + target, "print " + inUser}, r.calls(t))
}

func TestJobFailsWhenLaunchctlFails(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "1")

	_, err := r.launchd.Job(t.Context(), label)

	require.ErrorContains(t, err, "launchctl print "+target+" failed with status 1: launchctl print refused with 1")
}

func TestJobFailsWhenLaunchdRefusesTheBackgroundDomain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.answers(t, "print", "113", "125")

	_, err := r.launchd.Job(t.Context(), label)

	require.ErrorContains(t, err, "launchctl print "+inUser+" failed with status 125", "every account has its background domain")
}

func TestJobOfAJobBothDomainsHoldIsTheOneOfTheGraphicalSession(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.prints(t, printed)

	job, err := r.launchd.Job(t.Context(), label)

	require.NoError(t, err)
	assert.Equal(t, gui, job.Domain)
	assert.Equal(t, []string{"print " + target}, r.calls(t))
}

func TestLaunchctlThatCannotRun(t *testing.T) {
	t.Parallel()
	launchd := launchagent.NewLaunchctl(filepath.Join(t.TempDir(), "missing"), 501)

	_, err := launchd.Job(t.Context(), label)

	require.ErrorContains(t, err, "run launchctl print")
}

func TestAnAccountWithoutAScreenGetsTheServerInItsBackgroundDomain(t *testing.T) {
	t.Parallel()
	r := newRig(t, time.Minute)
	r.headless(t)
	r.answers(t, "bootout", "113", "0")
	r.answers(t, "print", "0", "113")
	r.prints(t, printed)
	a := launchagent.New(t.TempDir(), r.launchd)
	server := autostarttest.Server(t)

	require.NoError(t, a.Install(t.Context(), server))
	state, err := a.State(t.Context())
	require.NoError(t, err)
	require.NoError(t, a.Uninstall(t.Context()))

	assert.Equal(t, autostart.State{
		Installed: true, Server: server, Path: "/usr/bin:/bin:/usr/sbin:/sbin", Loaded: true, Session: "user/501", Background: true,
		Running: true, PID: 4242,
	}, state)
	assert.Equal(t, []string{
		"print gui/501",
		"bootout " + target, "bootout " + inUser,
		"enable " + inUser, "bootstrap user/501 " + a.Where(),
		"print " + target, "print " + inUser,
		"bootout " + target, "bootout " + inUser, "print " + target, "print " + inUser,
	}, r.calls(t))
	assert.NoFileExists(t, a.Where(), "uninstall removes the job")
}
