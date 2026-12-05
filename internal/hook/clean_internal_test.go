package hook

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
)

// phrases is a filter that redacts its phrases, as a secret the filter recognizes by its context.
type phrases []string

func (p phrases) Redact(text string) string {
	for _, phrase := range p {
		text = strings.ReplaceAll(text, phrase, "[redacted phrase]")
	}
	return text
}

func (phrases) NamesSecretFile(string) bool { return false }

// contextual is a filter that redacts sesame only next to open, as a secret recognized by the name
// before it, or by what follows it.
type contextual struct{}

func (contextual) Redact(text string) string {
	return strings.NewReplacer("open sesame", "open [redacted]", "sesame open", "[redacted] open").Replace(text)
}

func (contextual) NamesSecretFile(string) bool { return false }

// logLines is a mebibyte of lines of a log.
func logLines() string {
	var b strings.Builder
	for i := 0; b.Len() < 1<<20; i++ {
		fmt.Fprintf(&b, "line %06d of the log\n", i)
	}
	return b.String()[:1<<20]
}

func TestBoundLeavesAShortTextAsItIs(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "short", bound(cleaned{}, "short", 10))
}

func TestBoundMakesATextValidUTF8(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "a�b", bound(cleaned{}, "a\xffb", 10))
}

func TestBoundCutsALongTextAtTheEndsOfItsLines(t *testing.T) {
	t.Parallel()
	text := logLines()

	bounded := bound(cleaned{}, text, 100)

	head, tail, ok := strings.Cut(bounded, " bytes cut ...]\n")
	require.True(t, ok)
	head = head[:strings.LastIndex(head, "\n[... ")]
	assert.True(t, strings.HasPrefix(text, head+"\n"))
	assert.True(t, strings.HasSuffix(text, "\n"+tail))
	assert.GreaterOrEqual(t, len(head), boundKeep(100))
	assert.Less(t, len(head), boundKeep(100)+boundReach)
	assert.GreaterOrEqual(t, len(tail), boundKeep(100))
	assert.Less(t, len(tail), boundKeep(100)+boundReach)
}

func TestBoundCutsALineWithoutBreakAtItsBlanks(t *testing.T) {
	t.Parallel()
	text := "words " + strings.Repeat("éléphant ", 1<<17) + "end"

	bounded := bound(cleaned{}, text, 100)

	assert.True(t, utf8.ValidString(bounded))
	head, tail, ok := strings.Cut(bounded, "\n[... ")
	require.True(t, ok)
	_, tail, _ = strings.Cut(tail, " bytes cut ...]\n")
	assert.True(t, strings.HasSuffix(head, "éléphant"), "the head keeps its last word whole")
	assert.True(t, strings.HasPrefix(tail, "éléphant "), "the tail keeps its first word whole")
}

func TestBoundDropsTheRunWithoutBlankItsCutFallsIn(t *testing.T) {
	t.Parallel()
	text := "the head\n" + strings.Repeat("A", 1<<20) + "\nthe tail"

	assert.Equal(t, "the head\n[... "+strconv.Itoa(1<<20+2)+" bytes cut ...]\nthe tail", bound(cleaned{}, text, 100))
}

func TestBoundLeavesOutASecretTheFilterSeesAcrossItsCut(t *testing.T) {
	t.Parallel()
	filter := phrases{"open sesame"}
	keep := boundKeep(100)
	// The head ends at the first blank past keep, between the two words of the phrase.
	text := strings.Repeat("a", keep-3) + " open sesame " + strings.Repeat("b ", 1<<19)

	bounded := bound(filter, text, 100)

	assert.NotContains(t, bounded, "open")
	assert.NotContains(t, bounded, "sesame")
	assert.True(t, strings.HasPrefix(bounded, strings.Repeat("a", keep-3)+"\n[... "))
}

func TestBoundKeepsWhatTellsASecretOnTheOtherSideOfItsCut(t *testing.T) {
	t.Parallel()
	keep := boundKeep(100)
	head := strings.Repeat("a", keep-3) + " open sesame " + strings.Repeat("b ", 1<<19)
	tail := strings.Repeat("a ", 1<<19) + "sesame open " + strings.Repeat("b", keep-3)

	assert.True(t, strings.HasPrefix(bound(contextual{}, head, 100), strings.Repeat("a", keep-3)+" open\n[... "))
	assert.True(t, strings.HasSuffix(bound(contextual{}, tail, 100), " bytes cut ...]\nopen "+strings.Repeat("b", keep-3)))
}

func TestBoundLeavesASecretWithinItsHeadToTheCleaner(t *testing.T) {
	t.Parallel()
	filter := phrases{"open sesame"}
	keep := boundKeep(100)
	text := strings.Repeat("a", keep-100) + " open sesame " + strings.Repeat("b ", 1<<19)

	bounded := bound(filter, text, 100)

	assert.True(t, strings.HasPrefix(bounded, text[:keep]), "a secret wholly within the head is the cleaner's")
}

// pemKey is a private key in PEM of random lines of base64.
func pemKey() string {
	const base64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	random := rand.New(rand.NewPCG(1, 2))
	var b strings.Builder
	b.WriteString("-----BEGIN " + "RSA PRIVATE KEY-----\n")
	for range 40 {
		for range 64 {
			b.WriteByte(base64[random.IntN(len(base64))])
		}
		b.WriteByte('\n')
	}
	b.WriteString("-----END " + "RSA PRIVATE KEY-----")
	return b.String()
}

func TestBoundLeavesNoPartOfASecretAcrossItsCuts(t *testing.T) {
	t.Parallel()
	secrets := map[string]string{
		"github token": "gh" + "p_" + "A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8",
		"jwt":          "eyJ" + "hbGciOiJIUzI1NiJ9" + ".eyJ" + strings.Repeat("zdWIiOiJmYWtlIn0", 8) + "." + strings.Repeat("c2lnbmF0dXJl", 12),
		"private key":  pemKey(),
	}
	fillers := map[string]struct {
		text      string
		separator string
	}{
		"lines": {logLines(), "\n"},
		"words": {strings.Repeat("word ", (1<<20)/5), " "},
		"a run": {strings.Repeat("~", 1<<20), ""},
	}
	keep := boundKeep(capture.DefaultOutputBudget)
	for family, secret := range secrets {
		for kind, filler := range fillers {
			t.Run(family+" in "+kind, func(t *testing.T) {
				t.Parallel()
				filter := patterns.New()
				// The cleaner keeps the whole of what bound kept, around its cuts too.
				cleaner := capture.NewCleaner(filter, capture.Budgets{Message: 1 << 30})
				inserted := len(secret) + 2*len(filler.separator)
				for _, cut := range []string{"head", "tail"} {
					for _, before := range []int{len(secret) / 2, 1, len(secret) - 1} {
						// The secret straddles the cut, before of its bytes on the side of the head.
						at := keep - before - len(filler.separator)
						if cut == "tail" {
							at = len(filler.text) + inserted - keep - before - len(filler.separator)
						}
						text := filler.text[:at] + filler.separator + secret + filler.separator + filler.text[at:]
						cleaned := cleaner.Message(bound(filter, text, capture.DefaultOutputBudget))

						for i := 0; i+8 <= len(secret); i++ {
							if fragment := secret[i : i+8]; !strings.Contains(fragment, "\n") && strings.Contains(cleaned, fragment) {
								t.Errorf("across the %s, %d bytes before: %q is left", cut, before, fragment)
								break
							}
						}
					}
				}
			})
		}
	}
}

// longKey is a private key of lines lines of base64 that no filter of the test recognizes, and
// those lines.
func longKey(lines int) (string, []string) {
	keyLines := make([]string, lines)
	for i := range keyLines {
		keyLines[i] = fmt.Sprintf("%03d", i) + strings.Repeat("S2V5TGluZQ", 7)[:61]
	}
	return "-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\n\n" + strings.Join(keyLines, "\n") + "\n=Zm9v\n-----END PGP " +
		"PRIVATE KEY BLOCK-----\n", keyLines
}

func TestBoundKeepsNothingOfAKeyItsCutsSplitWhateverItsWindowSees(t *testing.T) {
	t.Parallel()
	key, lines := longKey(300)
	for name, text := range map[string]string{
		"its head": "gpg: exporting\n" + key + logLines()[:40<<10],
		"its tail": logLines()[:40<<10] + key + "gpg: exported\n",
	} {
		bounded := bound(cleaned{}, text, capture.DefaultOutputBudget)

		require.Contains(t, bounded, " bytes cut ...]", name)
		for _, l := range lines {
			if strings.Contains(bounded, l[:16]) {
				t.Errorf("across %s: %q is left", name, l[:16])
				break
			}
		}
	}
}

func TestBoundKeepsABlockWhole(t *testing.T) {
	t.Parallel()
	block := "-----BEGIN " + "CERTIFICATE-----\nTUlJQ2VydGlmaWNhdGU=\n-----END " + "CERTIFICATE-----\n"
	text := "the certificate:\n" + block + logLines()

	bounded := bound(cleaned{}, text, 100)

	assert.True(t, strings.HasPrefix(bounded, "the certificate:\n"+block), bounded[:200])
}
