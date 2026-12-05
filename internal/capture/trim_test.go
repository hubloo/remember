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

func TestAHeadThatNamesTheFirstLineOfAKeyInProseKeepsItsText(t *testing.T) {
	text := "Save it in a file that starts with `-----BEGIN " + "OPENSSH PRIVATE KEY-----`, then run ssh-add on it. " + strings.Repeat("More prose. ", 100)

	assert.Equal(t, 600, ClosedHead(text, 600))
	assert.Contains(t, trim(text, 400), "Save it in a file")
}

func TestTheCertificatesOfAnOutputAreKeptAtItsCuts(t *testing.T) {
	var b strings.Builder
	b.WriteString("CONNECTED(00000003)\n---\nCertificate chain\n")
	for i := range 2 {
		fmt.Fprintf(&b, " %d s:CN = example.com\n-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n", i, strings.Join(keyLines(30), "\n"))
	}
	b.WriteString("---\nServer certificate\nsubject=CN = example.com\n")
	text := b.String()
	inFirst, inSecond := strings.Index(text, "010"), strings.LastIndex(text, "020")

	assert.Equal(t, inFirst, ClosedHead(text, inFirst), "a head that cuts a certificate")
	assert.Equal(t, inSecond, OpenedTail(text, inSecond), "a tail that cuts a certificate")
}

func TestTheFirstLineOfAKeyWithinAJSONOpensABlock(t *testing.T) {
	text := `{"key": "-----BEGIN ` + `RSA PRIVATE KEY-----\n` + strings.Join(keyLines(30), `\n`) + `\n-----END ` + `RSA PRIVATE KEY-----\n"}`
	begin := strings.Index(text, "-----BEGIN")

	assert.Equal(t, begin, ClosedHead(text, begin+200))
	assert.Equal(t, len(text)-len(`\n"}`), OpenedTail(text, begin+200))
}

func TestAnyFirstLineOfAKeyBeforeItsLinesOpensABlock(t *testing.T) {
	lines := strings.Join(keyLines(30), "\n")
	for name, text := range map[string]string{
		"a blank after its dashes":  "-----BEGIN " + "RSA PRIVATE KEY----- \n" + lines,
		"a tab after its dashes":    "-----BEGIN " + "RSA PRIVATE KEY-----\t\n" + lines,
		"a CRLF":                    "-----BEGIN " + "RSA PRIVATE KEY-----\r\n" + strings.ReplaceAll(lines, "\n", "\r\n"),
		"a quote after its dashes":  `KEY="-----BEGIN ` + `RSA PRIVATE KEY-----'` + "\n" + lines,
		"its lines on its own line": "-----BEGIN " + "RSA PRIVATE KEY----- " + strings.ReplaceAll(lines, "\n", " "),
		"its lines in a json list":  `["-----BEGIN ` + `RSA PRIVATE KEY-----", "` + strings.ReplaceAll(lines, "\n", `", "`) + `"]`,
		"numbered lines":            "1\t-----BEGIN " + "RSA PRIVATE KEY-----\n" + "2\t" + strings.ReplaceAll(lines, "\n", "\n3\t"),
		"armor with its headers":    "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\nVersion: GnuPG v2\nComment: the deploy key\n\n" + lines,
		"nothing after it":          "the key:\n-----BEGIN " + "RSA PRIVATE KEY-----",
		"a diff":                    "+-----BEGIN " + "RSA PRIVATE KEY-----\n+" + strings.ReplaceAll(lines, "\n", "\n+"),
		"an email quote":            "> -----BEGIN " + "RSA PRIVATE KEY-----\n> " + strings.ReplaceAll(lines, "\n", "\n> "),
		"a comment of go":           "// -----BEGIN " + "RSA PRIVATE KEY-----\n// " + strings.ReplaceAll(lines, "\n", "\n// "),
		"a comment of a shell":      "# -----BEGIN " + "RSA PRIVATE KEY-----\n# " + strings.ReplaceAll(lines, "\n", "\n# "),
		"words after it":            "-----BEGIN " + "RSA PRIVATE KEY----- is the start\n" + lines,
	} {
		begin := strings.Index(text, "-----BEGIN")

		assert.Equal(t, begin, ClosedHead(text, len(text)-1), name)
	}
}

func TestAnyLastLineOfAKeyAfterItsLinesClosesABlock(t *testing.T) {
	lines := strings.Join(keyLines(30), "\n")
	for name, text := range map[string]string{
		"a blank before it":         lines + "\n -----END " + "RSA PRIVATE KEY-----\nthe end",
		"a quote before it":         lines + "\n\"-----END " + "RSA PRIVATE KEY-----\"\nthe end",
		"a short line before it":    lines + "\n=AbCd\n-----END " + "RSA PRIVATE KEY-----\nthe end",
		"its lines on its own line": strings.ReplaceAll(lines, "\n", " ") + " -----END " + "RSA PRIVATE KEY-----\nthe end",
		"numbered lines":            lines + "\n31\t-----END " + "RSA PRIVATE KEY-----\nthe end",
		"a diff":                    "+" + strings.ReplaceAll(lines, "\n", "\n+") + "\n+-----END " + "RSA PRIVATE KEY-----\nthe end",
		"an email quote":            "> " + strings.ReplaceAll(lines, "\n", "\n> ") + "\n> -----END " + "RSA PRIVATE KEY-----\nthe end",
		"a comment of go":           "// " + strings.ReplaceAll(lines, "\n", "\n// ") + "\n// -----END " + "RSA PRIVATE KEY-----\nthe end",
		"a comment of a shell":      "# " + strings.ReplaceAll(lines, "\n", "\n# ") + "\n# -----END " + "RSA PRIVATE KEY-----\nthe end",
		"words before it":           lines + "\nthe key ends -----END " + "RSA PRIVATE KEY-----\nthe end",
	} {
		end := strings.LastIndex(text, blockDash) + len(blockDash)

		assert.Equal(t, end, OpenedTail(text, 10), name)
	}
}

func TestATailThatNamesTheLastLineOfAKeyInProseKeepsItsText(t *testing.T) {
	text := strings.Repeat("More prose. ", 100) + "The file ends with `-----END " + "OPENSSH PRIVATE KEY-----`, then a line break."

	assert.Equal(t, 600, OpenedTail(text, 600))
}

func TestACutReadsABoundedNumberOfLinesOfBlocks(t *testing.T) {
	// A megabyte of lines of certificates, without a line break.
	begins := strings.Repeat("-----BEGIN CERTIFICATE----- ", 1<<20/28)
	ends := strings.Repeat("-----END CERTIFICATE----- ", 1<<20/26)

	assert.Equal(t, maxBlockLines*28, ClosedHead(begins, len(begins)), "the marker past the bound counts")
	assert.Equal(t, len(ends)-maxBlockLines*26-1, OpenedTail(ends, 0), "the marker past the bound counts")
}
