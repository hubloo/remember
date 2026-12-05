package doctor

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// ErrChecksFailed is returned when a check failed.
var ErrChecksFailed = errors.New("CHECKS_FAILED")

// Print writes each report on a line, its status, its name and its finding, with its fix on the
// line below it, then a line that counts them; it returns ErrChecksFailed when one failed. A
// warning fails nothing.
func Print(w io.Writer, reports []Report) error {
	width := 0
	for _, r := range reports {
		width = max(width, len(r.Name))
	}
	var b strings.Builder
	var failed, warned int
	for _, r := range reports {
		_, _ = fmt.Fprintf(&b, "%-4s  %-*s  %s\n", r.Status, width, r.Name, oneLine(r.Finding))
		if r.Status != StatusOK && r.Fix != "" {
			_, _ = fmt.Fprintf(&b, "%-4s  %-*s  fix: %s\n", "", width, "", oneLine(r.Fix))
		}
		switch r.Status {
		case StatusOK:
		case StatusWarn:
			warned++
		case StatusFail:
			failed++
		}
	}
	b.WriteString("\n" + summary(len(reports), warned, failed) + "\n")
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}
	if failed > 0 {
		return fmt.Errorf("%w: %d of %d", ErrChecksFailed, failed, len(reports))
	}
	return nil
}

// summary counts the checks: "all 8 checks are ok", "1 check fails, 2 warn, 5 are ok".
func summary(total, warned, failed int) string {
	switch {
	case warned+failed > 0:
	case total == 1:
		return "the check is ok"
	default:
		return fmt.Sprintf("all %d checks are ok", total)
	}
	var parts []string
	for _, count := range []struct {
		n         int
		one, many string
	}{
		{failed, "fails", "fail"},
		{warned, "warns", "warn"},
		{total - warned - failed, "is ok", "are ok"},
	} {
		if count.n == 0 {
			continue
		}
		verb := count.many
		if count.n == 1 {
			verb = count.one
		}
		switch {
		case parts != nil:
			parts = append(parts, fmt.Sprintf("%d %s", count.n, verb))
		case count.n == 1:
			parts = append(parts, "1 check "+verb)
		default:
			parts = append(parts, fmt.Sprintf("%d checks %s", count.n, verb))
		}
	}
	return strings.Join(parts, ", ")
}

// oneLine keeps a text on its line: an error may hold line breaks, or other control characters
// that would move the cursor of a terminal.
func oneLine(text string) string {
	return strings.Join(strings.FieldsFunc(text, unicode.IsControl), " ")
}
