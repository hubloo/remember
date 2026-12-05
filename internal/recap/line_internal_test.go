package recap

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestALineEndsWithTwoSpacesAndItsID(t *testing.T) {
	assert.Equal(t, "- Prefers small commits.  #1204", line{text: "Prefers small commits.", end: idEnd(1204)}.String())
}

func TestOneLineJoinsTheLinesOfAText(t *testing.T) {
	for text, want := range map[string]string{
		"Run the tests\nbefore a change.":            "Run the tests before a change.",
		"Run the tests\r\n  before a change.\n":      "Run the tests before a change.",
		"Run the tests before a change.":             "Run the tests before a change.",
		"  Run the tests \t before a change.  \n\n ": "Run the tests before a change.",
		"Already one line.":                          "Already one line.",
		"\n \n":                                      "",
	} {
		assert.Equal(t, want, oneLine(text), "%q", text)
	}
}

func TestCutLeavesAShortTextAsItIs(t *testing.T) {
	assert.Equal(t, "short", cut("short", 5))
	assert.Equal(t, "short", cut("short", 100))
}

func TestCutEndsWithAnEllipsisWithinItsLimit(t *testing.T) {
	got := cut("The release branches are cut every six months.", 20)

	assert.Equal(t, "The release branc…", got)
	assert.LessOrEqual(t, len(got), 20)
}

func TestCutNeverCutsARune(t *testing.T) {
	text := strings.Repeat("é", 50) // two bytes each

	for limit := len(ellipsis); limit < len(text); limit++ {
		got := cut(text, limit)

		assert.True(t, utf8.ValidString(got), "limit %d: %q", limit, got)
		assert.LessOrEqual(t, len(got), limit)
		assert.True(t, strings.HasSuffix(got, ellipsis), "limit %d", limit)
		assert.GreaterOrEqual(t, len(got), limit-1, "limit %d: at most the half of a rune lost", limit)
	}
}

func TestCutDropsTheSpacesBeforeItsEllipsis(t *testing.T) {
	assert.Equal(t, "Run the…", cut("Run the   tests before a change.", 13))
}
