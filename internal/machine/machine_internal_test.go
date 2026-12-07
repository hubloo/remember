package machine

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDepsGiveThisProgramByDefault(t *testing.T) {
	want, err := os.Executable()
	require.NoError(t, err)

	got, err := Deps{}.program()

	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestDepsGiveTheHostNameOfTheMachineByDefault(t *testing.T) {
	want, err := os.Hostname()
	require.NoError(t, err)

	got, err := Deps{}.hostname()

	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestDepsTellAnInputThatIsNoTerminalByDefault(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "input")
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	_, isFile := Deps{}.terminalOf(f)
	_, isReader := Deps{}.terminalOf(strings.NewReader("sk-example"))

	assert.False(t, isFile)
	assert.False(t, isReader)
}

func TestDepsReadHiddenOnlyFromATerminalByDefault(t *testing.T) {
	_, err := Deps{}.readHidden(-1)

	require.Error(t, err)
}

func TestPrintableDropsWhatDrivesTheTerminal(t *testing.T) {
	for text, want := range map[string]string{
		"\x1b[31mred\x1b[0m and plain":                          "[31mred[0m and plain",
		"see \x1b]8;;https://example.com/x\x07here\x1b]8;;\x07": "see ]8;;https://example.com/xhere]8;;",
		"\x1b]52;c;cm0gLXJmIH4=\x07copied":                      "]52;c;cm0gLXJmIH4=copied",
		"\u009b31mC1\u009d0;title\u009c":                        "31mC10;title",
		"a\rb\x00c\x7fd":                                        "abcd",
		"lines\n\tand tabs":                                     "lines\n\tand tabs",
		"invalid \x9b2J":                                        "invalid �2J",
	} {
		assert.Equal(t, want, printable(text), "%q", text)
	}
}
