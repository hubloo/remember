package capture

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrimKeepsATextThatFits(t *testing.T) {
	text := strings.Repeat("a", 64)

	assert.Equal(t, text, trim(text, 64))
	assert.Empty(t, trim("", 0))
}

func TestTrimKeepsTheHeadAndTheTail(t *testing.T) {
	text := "go test ./...\n" + strings.Repeat("ok  \texample.com/app\n", 200) + "FAIL\texample.com/app/auth\n"

	trimmed := trim(text, 200)

	assert.LessOrEqual(t, len(trimmed), 200)
	assert.True(t, strings.HasPrefix(trimmed, "go test ./...\n"), trimmed)
	assert.True(t, strings.HasSuffix(trimmed, "FAIL\texample.com/app/auth\n"), trimmed)
	head, rest, found := strings.Cut(trimmed, "\n[... ")
	require.True(t, found, trimmed)
	count, tail, found := strings.Cut(rest, " bytes cut ...]\n")
	require.True(t, found, trimmed)
	cut, err := strconv.Atoi(count)
	require.NoError(t, err)
	assert.Equal(t, len(text), len(head)+cut+len(tail))
	assert.Equal(t, text[:len(head)], head)
	assert.Equal(t, text[len(text)-len(tail):], tail)
}

func TestTrimNeverSplitsACharacter(t *testing.T) {
	text := strings.Repeat("é", 100) + strings.Repeat("🙂", 100) + strings.Repeat("日本", 50)
	for budget := 30; budget < 120; budget++ {
		trimmed := trim(text, budget)

		assert.True(t, utf8.ValidString(trimmed), "budget %d: %q", budget, trimmed)
		assert.LessOrEqual(t, len(trimmed), budget, "budget %d", budget)
	}
}

func TestTrimNeverSplitsAMarker(t *testing.T) {
	text := strings.Repeat("a", 40) + Marker("jwt") + strings.Repeat("b", 200)
	for budget := 60; budget < 160; budget++ {
		trimmed := trim(text, budget)

		assert.LessOrEqual(t, len(trimmed), budget, "budget %d", budget)
		if strings.Contains(trimmed, "[redacted") || strings.Contains(trimmed, "jwt]") {
			assert.Contains(t, trimmed, Marker("jwt"), "budget %d", budget)
		}
	}
	trimmed := trim(text, 120)
	assert.True(t, strings.HasPrefix(trimmed, strings.Repeat("a", 40)+Marker("jwt")), trimmed)
}

func TestTrimDropsWholeAMarkerTheTailWouldSplit(t *testing.T) {
	text := strings.Repeat("a", 200) + Marker("jwt") + strings.Repeat("b", 40)

	trimmed := trim(text, 120)

	assert.LessOrEqual(t, len(trimmed), 120)
	assert.NotContains(t, trimmed, "[redacted")
	assert.NotContains(t, trimmed, "jwt]")
	assert.True(t, strings.HasSuffix(trimmed, " bytes cut ...]\n"+strings.Repeat("b", 40)), trimmed)
}

func TestTrimGivesTheMarkerAloneForATinyBudget(t *testing.T) {
	text := strings.Repeat("a", 500)

	assert.Equal(t, "\n[... 500 bytes cut ...]\n", trim(text, 10))
	assert.Equal(t, "\n[... 500 bytes cut ...]\n", trim(text, 0))
}

func TestTrimStopsOnInvalidUTF8(t *testing.T) {
	text := strings.Repeat("\x80", 500)

	assert.LessOrEqual(t, len(trim(text, 100)), 100)
}

func TestBudgetsTakeTheirDefaults(t *testing.T) {
	var budgets Budgets

	assert.Equal(t, DefaultInputBudget, budgets.input())
	assert.Equal(t, DefaultOutputBudget, budgets.output())
	assert.Equal(t, DefaultMessageBudget, budgets.message())
	assert.Equal(t, DefaultAnswerBudget, budgets.answer())
	assert.Equal(t, DefaultInputBudget, Budgets{Input: -1}.input())
}

func TestBudgetsKeepTheirSizes(t *testing.T) {
	budgets := Budgets{Input: 100, Output: 300, Message: 500, Answer: 700}

	assert.Equal(t, 100, budgets.input())
	assert.Equal(t, 300, budgets.output())
	assert.Equal(t, 500, budgets.message())
	assert.Equal(t, 700, budgets.answer())
}

// assertCounted asserts that trimmed keeps a head and a tail of text, and that its marker counts
// what lies between them.
func assertCounted(t *testing.T, text, trimmed string) {
	t.Helper()
	head, rest, found := strings.Cut(trimmed, "\n[... ")
	require.True(t, found, trimmed)
	count, tail, found := strings.Cut(rest, " bytes cut ...]\n")
	require.True(t, found, trimmed)
	cut, err := strconv.Atoi(count)
	require.NoError(t, err)
	assert.Equal(t, len(text), len(head)+cut+len(tail))
	assert.True(t, strings.HasPrefix(text, head))
	assert.True(t, strings.HasSuffix(text, tail))
}

// keyLines are lines of base64 of a private key no pattern recognizes, made up, each told by its
// first 8 bytes.
func keyLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("%03d", i) + strings.Repeat("S2V5TGluZQ", 7)[:61]
	}
	return lines
}

// block is a block of PEM of lines.
func block(lines []string) string {
	return "-----BEGIN " + "EC PRIVATE KEY-----\n" + strings.Join(lines, "\n") + "\n-----END " + "EC PRIVATE KEY-----\n"
}

func TestTrimKeepsNothingOfABlockItsHeadOpensWithoutClosing(t *testing.T) {
	lines := keyLines(40)
	text := "the key:\n" + block(lines) + strings.Repeat("after the key\n", 100)

	trimmed := trim(text, 600)

	assert.True(t, strings.HasPrefix(trimmed, "the key:\n\n[... "), trimmed)
	assert.True(t, strings.HasSuffix(trimmed, "after the key\n"), trimmed)
	for _, l := range lines {
		assert.NotContains(t, trimmed, l[:8])
	}
	assertCounted(t, text, trimmed)
}

func TestTrimKeepsNothingOfABlockItsTailClosesWithoutOpening(t *testing.T) {
	lines := keyLines(40)
	text := strings.Repeat("before the key\n", 100) + block(lines) + "the end\n"

	trimmed := trim(text, 600)

	assert.True(t, strings.HasPrefix(trimmed, "before the key\n"), trimmed)
	assert.True(t, strings.HasSuffix(trimmed, " bytes cut ...]\n\nthe end\n"), trimmed)
	for _, l := range lines {
		assert.NotContains(t, trimmed, l[:8])
	}
	assertCounted(t, text, trimmed)
}

func TestTrimKeepsABlockItsHeadOrItsTailHoldsWhole(t *testing.T) {
	certificate := "-----BEGIN " + "CERTIFICATE-----\nTUlJQ2VydGlmaWNhdGU=\n-----END " + "CERTIFICATE-----\n"

	head := trim(certificate+strings.Repeat("a", 1000), 300)
	tail := trim(strings.Repeat("a", 1000)+certificate, 300)

	assert.True(t, strings.HasPrefix(head, certificate), head)
	assert.True(t, strings.HasSuffix(tail, certificate), tail)
}
