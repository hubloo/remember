package claudecode

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAWordIsQuotedOnlyWhenTheShellNeedsIt(t *testing.T) {
	for word, want := range map[string]string{
		"/opt/remember/bin/remember":       "/opt/remember/bin/remember",
		"/Users/Jo O'Neil/go/bin/remember": `'/Users/Jo O'\''Neil/go/bin/remember'`,
		"/opt/$HOME/remember":              `'/opt/$HOME/remember'`,
		"":                                 "''",
	} {
		assert.Equal(t, want, quote(word), word)
		words, ok := splitWords(quote(word) + " hook action")
		assert.True(t, ok, word)
		assert.Equal(t, []string{word, "hook", "action"}, words, word)
	}
}

func TestACommandLineIsSplitIntoItsWords(t *testing.T) {
	for line, want := range map[string][]string{
		"  remember   hook\taction ":         {"remember", "hook", "action"},
		`"/opt/my remember" hook "turn-end"`: {"/opt/my remember", "hook", "turn-end"},
		`/opt/my\ remember hook action`:      {"/opt/my remember", "hook", "action"},
		`"say \"done\"" now`:                 {`say "done"`, "now"},
		"remember hook turn-end && say done": {"remember", "hook", "turn-end", "&&", "say", "done"},
		"":                                   nil,
	} {
		words, ok := splitWords(line)

		assert.True(t, ok, line)
		assert.Equal(t, want, words, line)
	}
}

func TestAQuoteLeftOpenIsNoCommand(t *testing.T) {
	for _, line := range []string{`'remember hook action`, `"remember hook action`, `remember hook action\`} {
		_, ok := splitWords(line)

		assert.False(t, ok, line)
	}
}
