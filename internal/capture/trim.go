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
// marker it would cut whole, the tail giving up as many bytes, and the tail drops one whole.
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
	return text[:head] + cutMarker(tail-head) + text[tail:]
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
