package doctor_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/doctor"
)

// now is the time of the tests of the hooks log.
var now = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// logLine is a line of the hooks log, as zerolog writes it, at level and ago before now.
func logLine(level string, ago time.Duration) string {
	return fmt.Sprintf(`{"level":%q,"time":%q,"message":"send the queue"}`+"\n", level, now.Add(-ago).Format(time.RFC3339))
}

// writeLog writes the lines of a hooks log, and returns its path.
func writeLog(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hooks.log")
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600))
	return path
}

func hooksCheck(path string) doctor.Check {
	return doctor.NewHooksCheck(path, func() time.Time { return now })
}

func TestHooksCheckCountsTheErrorsOfTheLastDay(t *testing.T) {
	t.Parallel()
	path := writeLog(t,
		logLine("error", 30*time.Hour),
		logLine("info", 3*time.Hour),
		logLine("error", 3*time.Hour),
		"not json\n",
		"{torn\n",
		logLine("warn", 2*time.Hour),
		logLine("fatal", 2*time.Hour),
		logLine("error", time.Hour),
		logLine("error", 5*time.Hour),
	)
	check := hooksCheck(path)

	result := check.Run(t.Context())

	assert.Equal(t, "hooks-log", check.Name())
	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Equal(t, fmt.Sprintf("4 errors in the hooks log over the last day, the last at %s: the memory may miss what they were about",
		now.Add(-time.Hour).Local().Format("2 Jan 15:04")), result.Finding)
	assert.Equal(t, "read "+path+" for what failed", result.Fix)
}

func TestHooksCheckSaysOneError(t *testing.T) {
	t.Parallel()

	result := hooksCheck(writeLog(t, logLine("panic", time.Minute))).Run(t.Context())

	assert.True(t, strings.HasPrefix(result.Finding, "1 error in the hooks log"), result.Finding)
	assert.True(t, strings.HasSuffix(result.Finding, "the memory may miss what it was about"), result.Finding)
}

func TestHooksCheckPassesALogWithoutRecentErrors(t *testing.T) {
	t.Parallel()
	path := writeLog(t, logLine("error", 25*time.Hour), logLine("info", time.Hour), logLine("warn", time.Minute))

	result := hooksCheck(path).Run(t.Context())

	assert.Equal(t, doctor.OK("no error in the hooks log over the last day"), result)
}

func TestHooksCheckPassesWhenTheHooksLoggedNothing(t *testing.T) {
	t.Parallel()

	result := hooksCheck(filepath.Join(t.TempDir(), "hooks.log")).Run(t.Context())

	assert.Equal(t, doctor.OK("the hooks logged nothing yet"), result)
}

func TestHooksCheckReadsTheEndOfALargeLog(t *testing.T) {
	t.Parallel()
	// An error of the last hour, far up in the log, is past what is read; the line the tail starts
	// in the middle of is left out.
	lines := []string{logLine("error", time.Hour)}
	filler := logLine("info", time.Hour)
	for size := 0; size < 1<<20; size += len(filler) {
		lines = append(lines, filler)
	}
	lines = append(lines, logLine("error", time.Minute))

	result := hooksCheck(writeLog(t, lines...)).Run(t.Context())

	assert.True(t, strings.HasPrefix(result.Finding, "1 error in the hooks log"), result.Finding)
}

func TestHooksCheckWarnsOfALogItCannotRead(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "hooks.log")
	require.NoError(t, os.Mkdir(path, 0o700))

	result := hooksCheck(path).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "the hooks log cannot be read")
	assert.Equal(t, "make sure your account can read "+path, result.Fix)
}

func TestHooksCheckStopsAtItsDeadline(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	result := hooksCheck(writeLog(t, logLine("error", time.Minute))).Run(ctx)

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "context canceled")
}
