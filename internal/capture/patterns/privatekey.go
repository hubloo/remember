package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// pemLinePrefix is what may come before a line of a private key in PEM: the blanks of an indented
// block (key: |), the number of the line as cat -n, a read or a search prints it (2\t, 2→, 2:,
// key.pem:2:).
const pemLinePrefix = `[ \t]*(?:(?:[^\s:]+[:-])?[0-9]+[\t:→-])?[ \t]*`

// armorHeader is a header of a block of PEM (Proc-Type, DEK-Info, Comment) or of the ASCII armor
// of PGP (Version, Comment, Charset, Hash), before the blank line of its armor.
const armorHeader = `(?:Proc-Type|DEK-Info|Comment|Version|Charset|Hash): `

var (
	// pemLast is the last line of a private key in PEM.
	pemLast = regexp.MustCompile(`-----END ` + pemHeader)
	// pemLine is a line of a private key in PEM before its last, after the prefix a line may have:
	// a line of base64 (16 characters at least, or ended by its padding), the checksum of an armor
	// of PGP (=XXXX), a header, or an empty line.
	pemLine = regexp.MustCompile(`^(` + pemLinePrefix + `)(?:[A-Za-z0-9+/]{16,}=*|[A-Za-z0-9+/]*={1,2}|=[A-Za-z0-9+/]{4}|` +
		armorHeader + `.*|)\\?\r?$`)
	// pemShort is the last line of base64 of a key, before its last line or its checksum, which
	// may be as short as 4 characters, its padding left out when it needs none.
	pemShort = regexp.MustCompile(`^(` + pemLinePrefix + `)[A-Za-z0-9+/]+={0,2}\\?\r?$`)
	// pemTail is the base64 that ends a line, which may be the part of a line of a key a cut left.
	pemTail = regexp.MustCompile(`[A-Za-z0-9+/=]{16,}$`)
)

// redactKeyTails redacts the lines of a private key in PEM before each last line left without its
// first, as the tail of a file, a read from an offset or an output whose start was cut print it:
// back from the last line, as far as its lines of base64 go, and the part of a line of base64
// that ends the line before them.
func redactKeyTails(text string) string {
	matches := pemLast.FindAllStringIndex(text, -1)
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start := keyStart(text, keyLineStart(text, m[0]))
		if start >= keyLineStart(text, m[0]) || start < last {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(capture.Marker("private key"))
		last = m[1]
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// keyStart returns where the lines of a key that end at the line starting at end start, going
// back line by line while they read as lines of a key: the lines of a text, or the strings of a
// list that each hold a line, as the source of a notebook does. The line before the last line or
// the checksum may be short: it is taken once a line of the key before it is, a word on its own
// before a last line being no key.
func keyStart(text string, end int) int {
	// short is where the key starts without the short line taken last, until a line before it
	// shows it is one of a key; -1 when no line waits for one.
	start, short, last := end, -1, true
	for {
		lineEnd, ok := separatorBefore(text, start)
		if !ok {
			return keptStart(start, short)
		}
		from := keyLineStart(text, lineEnd)
		line := text[from:lineEnd]
		m := pemLine.FindStringSubmatchIndex(line)
		if m == nil && last {
			if m = pemShort.FindStringSubmatchIndex(line); m != nil {
				start, short, last = from+m[3], start, false
				continue
			}
		}
		if m == nil {
			if tail := pemTail.FindStringIndex(line); tail != nil {
				return from + tail[0]
			}
			return keptStart(start, short)
		}
		body := strings.TrimRight(line[m[3]:], "\\\r")
		if body != "" {
			short = -1
		}
		// A checksum (=XXXX) follows the last line of base64 of an armor.
		start, last = from+m[3], strings.HasPrefix(body, "=")
	}
}

// keptStart returns start, or short when the short line that starts the key at start waits for a
// line of the key before it.
func keptStart(start, short int) int {
	if short >= 0 {
		return short
	}
	return start
}

// lookBack bounds how far back from a position the rules look for the start of its line: what
// they read there, the prefix of a name or a line of a key, is short, and a long line then costs
// no more than a short one at each name it holds.
const lookBack = 256

// lineStart returns where the line of pos starts: after a newline, or after the escape of one in
// a JSON string; lookBack bytes before pos when it starts further back.
func lineStart(text string, pos int) int {
	start, _ := lineOf(text, pos)
	return start
}

// lineOf returns where the line of pos starts, as lineStart does, and whether it starts after the
// escape of a newline, which says the line sits in a JSON string.
func lineOf(text string, pos int) (start int, inString bool) {
	from := max(0, pos-lookBack)
	window := text[from:pos]
	newline := strings.LastIndexByte(window, '\n') + 1
	if escaped := strings.LastIndex(window[newline:], `\n`); escaped >= 0 {
		return from + newline + escaped + 2, true
	}
	return from + newline, false
}

// lineCut reports whether start, which lineStart returned, is lookBack bytes before its position
// rather than the start of its line.
func lineCut(text string, start int) bool {
	return start > 0 && text[start-1] != '\n' && (start < 2 || text[start-2:start] != `\n`)
}

// keyLineStart returns where the line of a key that holds pos starts: as lineStart does, or after
// the quote that opens it when it is an item of a list of strings.
func keyLineStart(text string, pos int) int {
	start := lineStart(text, pos)
	if q := strings.LastIndexByte(text[start:pos], '"'); q >= 0 && itemOpens(text, start+q) {
		return start + q + 1
	}
	return start
}

// itemOpens reports whether the quote at q opens an item of a list: a comma or a bracket comes
// before it, past blanks and newlines.
func itemOpens(text string, q int) bool {
	i := blanksBefore(text, q)
	return i > 0 && (text[i-1] == ',' || text[i-1] == '[')
}

// blanksBefore returns where the blanks and the newlines that end text[:pos] start.
func blanksBefore(text string, pos int) int {
	for pos > 0 && strings.IndexByte(" \t\r\n", text[pos-1]) >= 0 {
		pos--
	}
	return pos
}

// separatorBefore returns where the line before the one starting at pos ends, before the newline,
// or its escape, that separates them, a carriage return included, or before the quotes and the
// comma between two strings of a list and the escaped newline that ends the first; false when pos
// starts the text, or a string that follows none.
func separatorBefore(text string, pos int) (int, bool) {
	switch {
	case pos > 0 && text[pos-1] == '\n':
		pos--
		if pos > 0 && text[pos-1] == '\r' {
			pos--
		}
		return pos, true
	case pos > 1 && text[pos-2:pos] == `\n`:
		pos -= 2
		if pos > 1 && text[pos-2:pos] == `\r` {
			pos -= 2
		}
		return pos, true
	case pos > 0 && text[pos-1] == '"':
		i := blanksBefore(text, pos-1)
		if i == 0 || text[i-1] != ',' {
			return 0, false
		}
		i = blanksBefore(text, i-1)
		if i < 2 || text[i-1] != '"' || text[i-2] == '\\' {
			return 0, false
		}
		end := i - 1
		if strings.HasSuffix(text[:end], `\n`) {
			end -= 2
			if strings.HasSuffix(text[:end], `\r`) {
				end -= 2
			}
		}
		return end, true
	}
	return 0, false
}
