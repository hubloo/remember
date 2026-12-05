package doctor_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/doctor"
)

func TestPrintWritesALinePerCheckAndTheFixBelowIt(t *testing.T) {
	t.Parallel()
	var out strings.Builder

	err := doctor.Print(&out, []doctor.Report{
		{Name: "home", Result: doctor.OK("/Users/you/.remember, for its owner alone")},
		{Name: "claude-code", Result: doctor.Warn("Claude Code is old", "run `claude update`")},
		{Name: "running", Result: doctor.Fail("the server does not run", "run `remember install`")},
	})

	require.ErrorIs(t, err, doctor.ErrChecksFailed)
	require.EqualError(t, err, "CHECKS_FAILED: 1 of 3")
	assert.Equal(t, ""+
		"ok    home         /Users/you/.remember, for its owner alone\n"+
		"warn  claude-code  Claude Code is old\n"+
		"                   fix: run `claude update`\n"+
		"fail  running      the server does not run\n"+
		"                   fix: run `remember install`\n"+
		"\n"+
		"1 check fails, 1 warns, 1 is ok\n", out.String())
}

func TestPrintFailsNothingForAWarning(t *testing.T) {
	t.Parallel()
	var out strings.Builder

	err := doctor.Print(&out, []doctor.Report{
		{Name: "home", Result: doctor.OK("fine")},
		{Name: "hooks", Result: doctor.Warn("3 errors", "read the log")},
		{Name: "autostart", Result: doctor.Warn("not installed", "run `remember install`")},
	})

	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(out.String(), "\n2 checks warn, 1 is ok\n"), out.String())
}

func TestPrintCountsTheChecks(t *testing.T) {
	t.Parallel()
	ok, warn, fail := doctor.OK("fine"), doctor.Warn("late", "wait"), doctor.Fail("gone", "start")
	for summary, results := range map[string][]doctor.Result{
		"the check is ok":                  {ok},
		"all 3 checks are ok":              {ok, ok, ok},
		"2 checks fail, 2 are ok":          {fail, ok, fail, ok},
		"1 check warns":                    {warn},
		"3 checks fail, 2 warn, 1 is ok":   {fail, warn, fail, ok, warn, fail},
		"1 check fails, 1 warns, 2 are ok": {ok, warn, ok, fail},
	} {
		reports := make([]doctor.Report, len(results))
		for i, result := range results {
			reports[i] = doctor.Report{Name: "check", Result: result}
		}
		var out strings.Builder

		_ = doctor.Print(&out, reports)

		assert.True(t, strings.HasSuffix(out.String(), "\n\n"+summary+"\n"), "%s: %s", summary, out.String())
	}
}

func TestPrintKeepsEachFindingOnItsLine(t *testing.T) {
	t.Parallel()
	var out strings.Builder

	_ = doctor.Print(&out, []doctor.Report{
		{Name: "running", Result: doctor.Fail("dial unix:\nrefused\x1b[2J", "start\r\nit")},
	})

	assert.Equal(t, ""+
		"fail  running  dial unix: refused [2J\n"+
		"               fix: start it\n"+
		"\n"+
		"1 check fails\n", out.String())
}

func TestPrintLeavesOutTheFixOfACheckThatIsOK(t *testing.T) {
	t.Parallel()
	var out strings.Builder

	require.NoError(t, doctor.Print(&out, []doctor.Report{{Name: "home", Result: doctor.Result{Finding: "fine", Fix: "nothing"}}}))

	assert.NotContains(t, out.String(), "fix")
}

// broken is a writer that fails.
type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestPrintFailsWhenItCannotWrite(t *testing.T) {
	t.Parallel()

	err := doctor.Print(broken{}, []doctor.Report{{Name: "home", Result: doctor.OK("fine")}})

	require.ErrorContains(t, err, "write the report: closed pipe")
}
