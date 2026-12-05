package recap

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ellipsis ends a line the recap cut.
const ellipsis = "…"

// line is a line of memory before it is written: its text, which a share too small for it cuts,
// and its end, which nothing cuts, since the agent needs it whole: the machine and the day of a
// thread, then the id that `get` reads.
type line struct {
	text string
	end  string
}

// String writes l as an item of the list of its section.
func (l line) String() string {
	return "- " + l.text + l.end
}

// idEnd is the end of every line of memory: two spaces and the id of its record.
func idEnd(id int64) string {
	return "  #" + strconv.FormatInt(id, 10)
}

// oneLine keeps a text to one line, whatever the memory wrote: a line break would end the item of
// the list, and the rest would read as something else than memory.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// cut cuts s to limit bytes at most, between two runes, the last of them "…" when it cut; limit
// leaves room for "…".
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit - len(ellipsis)
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.TrimRightFunc(s[:end], unicode.IsSpace) + ellipsis
}
