package doctor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"
)

const (
	// recently is how far back the hooks log is read: an error older than that was seen, or
	// fixed, since.
	recently = 24 * time.Hour
	// logTail bounds what is read of the end of the hooks log: it holds days of lines.
	logTail = 1 << 20
)

// hooksCheck counts the errors the hooks logged recently. It reads the level and the time of each
// JSON line alone, never its message; a line of another form, such as one of a log made for people
// to read (REMEMBER_LOG_PRETTY), is passed over.
type hooksCheck struct {
	log string
	now func() time.Time
}

// NewHooksCheck returns the check of the hooks log at path, now the time it is.
func NewHooksCheck(path string, now func() time.Time) Check {
	return hooksCheck{log: path, now: now}
}

func (hooksCheck) Name() string { return "hooks-log" }

func (c hooksCheck) Run(ctx context.Context) Result {
	errs, last, err := c.count(ctx)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return OK("the hooks logged nothing yet")
	case err != nil:
		return Warn(fmt.Sprintf("the hooks log cannot be read: %v", err), "make sure your account can read "+c.log)
	case errs == 0:
		return OK("no error in the hooks log over the last day")
	}
	return Warn(fmt.Sprintf("%d %s in the hooks log over the last day, the last at %s: the memory may miss %s",
		errs, plural(errs, "error", "errors"), last.Local().Format("2 Jan 15:04"), plural(errs, "what it was about", "what they were about")),
		"read "+c.log+" for what failed")
}

// logLine is what the check reads of a line of the log.
type logLine struct {
	Level string    `json:"level"`
	Time  time.Time `json:"time"`
}

// count returns how many lines of the end of the log are errors of the last day, and the time of
// the last one.
func (c hooksCheck) count(ctx context.Context) (int, time.Time, error) {
	f, err := os.Open(c.log)
	if err != nil {
		return 0, time.Time{}, err //nolint:wrapcheck // says the file
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("inspect the hooks log: %w", err)
	}
	start := max(info.Size()-logTail, 0)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return 0, time.Time{}, fmt.Errorf("read the hooks log: %w", err)
	}
	since := c.now().Add(-recently)
	var errs int
	var last time.Time
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 0, 64<<10), logTail)
	for first := start > 0; lines.Scan(); first = false {
		if err := ctx.Err(); err != nil {
			return 0, time.Time{}, err //nolint:wrapcheck // the deadline of the check
		}
		// The first line of a tail starts in the middle of a line.
		if first {
			continue
		}
		var line logLine
		if !bytes.HasPrefix(lines.Bytes(), []byte("{")) || json.Unmarshal(lines.Bytes(), &line) != nil {
			continue
		}
		if !isError(line.Level) || line.Time.Before(since) {
			continue
		}
		errs++
		if line.Time.After(last) {
			last = line.Time
		}
	}
	if err := lines.Err(); err != nil {
		return 0, time.Time{}, fmt.Errorf("read the hooks log: %w", err)
	}
	return errs, last, nil
}

// isError tells whether a level of zerolog is an error or worse.
func isError(level string) bool {
	return level == "error" || level == "fatal" || level == "panic"
}

// plural is one when n is 1, many otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
