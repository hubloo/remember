package capture

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The default budgets of the trimming, in bytes. A turn holds tens of actions and its journal
// entry is written from a trace of a few thousand tokens: an input says what the agent asked in
// its first kilobyte, an output keeps its head, how a command started, and its tail, how it
// ended: the error, the summary of the tests. The message of the user and the answer of the
// agent say what the turn was about, and keep more.
const (
	DefaultInputBudget   = 1 << 10
	DefaultOutputBudget  = 2 << 10
	DefaultMessageBudget = 8 << 10
	DefaultAnswerBudget  = 8 << 10
)

// Budgets are the sizes, in bytes, past which the texts of a turn are cut; a budget of zero or
// less takes its default.
type Budgets struct {
	// Input and Output are those of the input and the output of a tool.
	Input  int
	Output int
	// Message is that of the message of the user, Answer that of an answer of the agent.
	Message int
	Answer  int
}

func (b Budgets) input() int   { return orDefault(b.Input, DefaultInputBudget) }
func (b Budgets) output() int  { return orDefault(b.Output, DefaultOutputBudget) }
func (b Budgets) message() int { return orDefault(b.Message, DefaultMessageBudget) }
func (b Budgets) answer() int  { return orDefault(b.Answer, DefaultAnswerBudget) }

func orDefault(budget, fallback int) int {
	if budget <= 0 {
		return fallback
	}
	return budget
}

// trim returns text as it is when it fits in budget bytes. Otherwise it keeps the head and the
// tail of text around a line saying how many bytes were cut, budget bytes in all, and never
// splits a UTF-8 character; a budget too small for that line gives the line alone.
//
// It trims a text whose secrets are redacted already, since a cut through a secret would leave a
// part of it that no pattern recognizes, and it never splits the marker of one: the head keeps a
// marker it would cut whole, the tail giving up as many bytes, and the tail drops one whole. Nor
// does it keep a part of a block it cuts (ClosedHead, OpenedTail), whatever the filter saw of it.
func trim(text string, budget int) string {
	if len(text) <= budget {
		return text
	}
	// The marker is longest when everything is cut: what it takes of the budget is never more.
	keep := max(budget-len(cutMarker(len(text))), 0)
	head := runeStart(text, keep-keep/2, -1)
	tail := runeStart(text, len(text)-keep/2, +1)
	if end, ok := markerEnd(text, head); ok {
		tail = runeStart(text, min(tail+end-head, len(text)), +1)
		head = end
	}
	if end, ok := markerEnd(text, tail); ok {
		tail = end
	}
	head, tail = ClosedHead(text, head), OpenedTail(text, tail)
	return text[:head] + cutMarker(tail-head) + text[tail:]
}

// The lines that open and close a block of PEM, or of the armor of OpenPGP: a private key, among
// others.
const (
	blockBegin = "-----BEGIN "
	blockEnd   = "-----END "
	blockDash  = "-----"
)

// ClosedHead returns end, or where a head of text cut at end ends instead so that it closes every
// block it opens: before the first line of the block it leaves open. Between its first line and
// its last, a block of a private key holds lines of base64 that only those two lines tell from any
// other, and a cut that leaves one of them out leaves the rest to no filter.
func ClosedHead(text string, end int) int {
	from := 0
	if i := strings.LastIndex(text[:end], blockEnd); i >= 0 {
		from = i + len(blockEnd)
	}
	if i := strings.Index(text[from:end], blockBegin); i >= 0 {
		return from + i
	}
	return end
}

// OpenedTail returns start, or where a tail of text cut at start starts instead so that it opens
// every block it closes: after the last line of the last block it closes without opening it.
func OpenedTail(text string, start int) int {
	tail := text[start:]
	if i := strings.Index(tail, blockBegin); i >= 0 {
		tail = tail[:i]
	}
	i := strings.LastIndex(tail, blockEnd)
	if i < 0 {
		return start
	}
	// The last line ends with its dashes, or with the line, or the text, when it lacks them.
	rest := text[start+i+len(blockEnd):]
	line := rest
	if n := strings.IndexByte(rest, '\n'); n >= 0 {
		line = rest[:n]
	}
	if d := strings.Index(line, blockDash); d >= 0 {
		line = line[:d+len(blockDash)]
	}
	return start + i + len(blockEnd) + len(line)
}

// cutMarker is the line that takes the place of n bytes cut.
func cutMarker(n int) string {
	return "\n[... " + strconv.Itoa(n) + " bytes cut ...]\n"
}

// runeStart moves i by step until it is the start of a character of text, or its end, within the
// few bytes of a character: invalid UTF-8 has no start to find.
func runeStart(text string, i, step int) int {
	for range utf8.UTFMax - 1 {
		if i <= 0 || i >= len(text) || utf8.RuneStart(text[i]) {
			break
		}
		i += step
	}
	return i
}

// longestMarker bounds the length of a Marker, whose families are a few words.
const longestMarker = 64

// markerEnd returns the end of the Marker of text that pos falls inside of, its start excluded,
// if any.
func markerEnd(text string, pos int) (int, bool) {
	from := max(pos-longestMarker, 0)
	i := strings.LastIndex(text[from:min(pos+len(markerStart)-1, len(text))], markerStart)
	if i < 0 {
		return 0, false
	}
	end := from + i + strings.IndexByte(text[from+i:], ']') + 1
	return end, end > pos
}
