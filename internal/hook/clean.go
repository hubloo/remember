package hook

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hubloo/remember/internal/capture"
)

// The bounds of the messages a recall carries, and of the names a trace holds, before the cleaner of
// capture redacts them: the redaction of the megabytes a message may hold would spend the budget of
// its hook, and the cleaner keeps of a text its head and its tail, half its budget each.
const (
	// boundRoom is what a text keeps past twice its budget on each side of its cut, for the
	// secrets the redaction shortens, a private key of 4096 bits taking 3 KiB: what the cleaner
	// keeps of each end lies within what bound kept.
	boundRoom = 4 << 10
	// boundReach is how far a cut goes on to end at a line, or at a blank.
	boundReach = 4 << 10
	// secretReach is how far around a cut the filter looks for a secret the cut would split: the
	// longest secret it recognizes, with what tells it, but for a private key, which may run far
	// longer and which its first and last lines tell (clearHead, clearTail).
	secretReach = 8 << 10
)

// cleaned is the filter of the texts the cleaner of capture cleaned already, which it cuts further.
type cleaned struct{}

func (cleaned) Redact(text string) string { return text }

func (cleaned) NamesSecretFile(string) bool { return false }

// boundKeep is what bound keeps of each end of a text of budget.
func boundKeep(budget int) int { return 2*budget + boundRoom }

// bound returns text as valid UTF-8 (valid), cut down to its head and its tail, as cutText does,
// when it is far longer than budget.
func bound(filter capture.SecretFilter, text string, budget int) string {
	keep := boundKeep(budget)
	return cutText(filter, valid(text), keep, keep)
}

// valid returns text as valid UTF-8, the protobuf of the API takes nothing else.
func valid(text string) string {
	return strings.ToValidUTF8(text, "\uFFFD")
}

// cutText returns text as it is when it holds little more than head and tail bytes. Otherwise it
// keeps about head bytes of its start and tail of its end around a line that says how many bytes
// it cut, none on a side of zero. A cut splits no word, nor any secret the filter recognizes: it
// goes on to the end of a line within boundReach, else to a blank; in a longer run without a blank
// it drops the run; and it leaves out a secret the filter sees across it whole, and a block of PEM
// it would split.
func cutText(filter capture.SecretFilter, text string, head, tail int) string {
	if len(text) <= head+tail+2*boundReach {
		return text
	}
	end, start := 0, len(text)
	if head > 0 {
		end = headEnd(filter, text, head)
	}
	if tail > 0 {
		start = tailStart(filter, text, len(text)-tail)
	}
	return text[:end] + cutMarker(start-end) + text[start:]
}

// cutMarker is the line that takes the place of n bytes cut, as the cleaner of capture writes it.
func cutMarker(n int) string {
	return "\n[... " + strconv.Itoa(n) + " bytes cut ...]\n"
}

// headEnd returns where the head of text that keeps its first n bytes ends, n+boundReach being
// within text.
func headEnd(filter capture.SecretFilter, text string, n int) int {
	reach := text[n : n+boundReach]
	end := 0
	if i := strings.IndexByte(reach, '\n'); i >= 0 {
		end = n + i
	} else if i := strings.IndexFunc(reach, unicode.IsSpace); i >= 0 {
		end = n + i
	} else {
		end = blankBefore(text, n)
	}
	return clearHead(filter, text, end)
}

// tailStart returns where the tail of text that keeps its bytes from n starts, n-boundReach being
// within text.
func tailStart(filter capture.SecretFilter, text string, n int) int {
	reach := text[n-boundReach : n]
	start := 0
	if i := strings.LastIndexByte(reach, '\n'); i >= 0 {
		start = n - boundReach + i + 1
	} else if i := strings.LastIndexFunc(reach, unicode.IsSpace); i >= 0 {
		start = blankAfter(text, n-boundReach+i)
	} else {
		start = blankAfter(text, n)
	}
	return clearTail(filter, text, start)
}

// clearHead returns end, the end of a head of text, or where the head ends instead so that no
// secret crosses it: before the first secret the filter sees across end, back to a blank, and
// before the first line of a block the head would leave open (capture.ClosedHead), however far
// beyond what the filter sees around end the block goes.
func clearHead(filter capture.SecretFilter, text string, end int) int {
	from, to := max(end-secretReach, 0), min(end+secretReach, len(text))
	if !seesNoneAcross(filter, text, from, end, to) {
		whole := text[from:to]
		if first := from + commonPrefix(whole, filter.Redact(whole)); first < end {
			end = blankBefore(text, first)
		}
	}
	return capture.ClosedHead(text, end)
}

// clearTail returns start, the start of a tail of text, or where the tail starts instead so that
// no secret crosses it: after the last secret the filter sees across start, on to a blank, and
// after the last line of a block the tail would close without opening (capture.OpenedTail).
func clearTail(filter capture.SecretFilter, text string, start int) int {
	from, to := max(start-secretReach, 0), min(start+secretReach, len(text))
	if !seesNoneAcross(filter, text, from, start, to) {
		whole := text[from:to]
		if last := to - commonSuffix(whole, filter.Redact(whole)); last > start {
			start = blankAfter(text, last)
		}
	}
	return capture.OpenedTail(text, start)
}

// seesNoneAcross says whether the filter redacts text[from:to] as its two parts on each side of at:
// no secret it recognizes crosses at.
func seesNoneAcross(filter capture.SecretFilter, text string, from, at, to int) bool {
	whole := text[from:to]
	redacted := filter.Redact(whole)
	return redacted == whole || redacted == filter.Redact(text[from:at])+filter.Redact(text[at:to])
}

// blankBefore returns where the last blank of text before i starts, or 0 when none does.
func blankBefore(text string, i int) int {
	return max(strings.LastIndexFunc(text[:i], unicode.IsSpace), 0)
}

// blankAfter returns where text goes on after its first blank from i, or its end when none is.
func blankAfter(text string, i int) int {
	j := strings.IndexFunc(text[i:], unicode.IsSpace)
	if j < 0 {
		return len(text)
	}
	_, size := utf8.DecodeRuneInString(text[i+j:])
	return i + j + size
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func commonSuffix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}
