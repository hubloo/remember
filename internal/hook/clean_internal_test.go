package hook

import (
	"encoding/json"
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

func TestBoundJSONCutsTheStringsOfAJSONAsJSON(t *testing.T) {
	t.Parallel()
	stdout := logLines()
	output, err := json.Marshal(map[string]any{"stdout": stdout, "stderr": "", "interrupted": false, "error": nil})
	require.NoError(t, err)

	bounded := boundJSON(cleaned{}, string(output), capture.DefaultOutputBudget)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(bounded), &got), "the output stays JSON")
	assert.Empty(t, got["stderr"])
	assert.Equal(t, false, got["interrupted"])
	assert.Contains(t, got, "error")
	text, ok := got["stdout"].(string)
	require.True(t, ok)
	assert.Contains(t, text, " bytes cut ...]\n")
	assert.Less(t, len(bounded), 2*boundKeep(capture.DefaultOutputBudget)+2*boundReach+64)
}

func TestBoundJSONDropsTheMiddleOfAHugeArray(t *testing.T) {
	t.Parallel()
	names := make([]string, 100_000)
	for i := range names {
		names[i] = fmt.Sprintf("src/file%06d.go", i)
	}
	output, err := json.Marshal(map[string]any{"filenames": names, "numFiles": len(names)})
	require.NoError(t, err)

	bounded := boundJSON(cleaned{}, string(output), capture.DefaultOutputBudget)

	var got struct {
		Filenames []string `json:"filenames"`
		NumFiles  int      `json:"numFiles"`
	}
	require.NoError(t, json.Unmarshal([]byte(bounded), &got))
	assert.Equal(t, 100_000, got.NumFiles)
	require.Greater(t, len(got.Filenames), 2)
	assert.Equal(t, names[0], got.Filenames[0])
	assert.Equal(t, names[len(names)-1], got.Filenames[len(got.Filenames)-1])
	assert.Contains(t, bounded, ` bytes cut ...]"`)
	assert.Less(t, len(bounded), 2*boundKeep(capture.DefaultOutputBudget)+2*boundReach)
}

func TestBoundJSONDropsTheMiddleOfAHugeObjectAndCutsItsLongNames(t *testing.T) {
	t.Parallel()
	// The names sort before the long one, which ends the object.
	fields := map[string]int{"z " + strings.Repeat("long name ", 1<<17): 1}
	for i := range 50_000 {
		fields[fmt.Sprintf("field%06d", i)] = i
	}
	output, err := json.Marshal(fields)
	require.NoError(t, err)

	bounded := boundJSON(cleaned{}, string(output), capture.DefaultOutputBudget)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(bounded), &got))
	assert.Contains(t, got, "field000000")
	assert.NotContains(t, got, "field049999")
	assert.Less(t, len(bounded), 2*boundKeep(capture.DefaultOutputBudget)+4*boundReach+2*keyReach)
	for name := range got {
		if strings.HasPrefix(name, "z long name") {
			assert.Contains(t, name, " bytes cut ...]")
			return
		}
	}
	t.Error("the long name is left out")
}

func TestBoundJSONCutsTheJSONAStringHoldsAsJSON(t *testing.T) {
	t.Parallel()
	printed, err := json.Marshal(map[string]any{"items": strings.Split(logLines(), "\n")})
	require.NoError(t, err)
	output, err := json.Marshal(map[string]any{"stdout": string(printed)})
	require.NoError(t, err)

	bounded := boundJSON(cleaned{}, string(output), capture.DefaultOutputBudget)

	var got struct{ Stdout string }
	require.NoError(t, json.Unmarshal([]byte(bounded), &got))
	assert.True(t, json.Valid([]byte(got.Stdout)), "the JSON a command printed stays JSON for the cleaner")
}

func TestBoundJSONCutsATextThatIsNotJSONAsAText(t *testing.T) {
	t.Parallel()
	output, err := json.Marshal(map[string]any{"stdout": logLines()})
	require.NoError(t, err)
	for name, text := range map[string]string{
		"not json":       "{not json\n" + logLines(),
		"an array of it": "[not json\n" + logLines(),
		"json then more": string(output) + "\nmore",
	} {
		assert.Equal(t, bound(cleaned{}, text, capture.DefaultOutputBudget), boundJSON(cleaned{}, text, capture.DefaultOutputBudget), name)
	}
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
				cleaner := capture.NewCleaner(filter, capture.Budgets{Input: 1 << 30, Output: 1 << 30})
				inserted := len(secret) + 2*len(filler.separator)
				for _, cut := range []string{"head", "tail"} {
					for _, before := range []int{len(secret) / 2, 1, len(secret) - 1} {
						// The secret straddles the cut, before of its bytes on the side of the head.
						at := keep - before - len(filler.separator)
						if cut == "tail" {
							at = len(filler.text) + inserted - keep - before - len(filler.separator)
						}
						text := filler.text[:at] + filler.separator + secret + filler.separator + filler.text[at:]
						output, err := json.Marshal(map[string]string{"stdout": text})
						require.NoError(t, err)
						for form, output := range map[string]string{"text": text, "json": string(output)} {
							_, cleaned := cleaner.Action(`{"command":"cat log"}`, boundJSON(filter, output, capture.DefaultOutputBudget))

							for i := 0; i+8 <= len(secret); i++ {
								if fragment := secret[i : i+8]; !strings.Contains(fragment, "\n") && strings.Contains(cleaned, fragment) {
									t.Errorf("across the %s, %d bytes before, as %s: %q is left", cut, before, form, fragment)
									break
								}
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
	block := "-----BEGIN " + "CERTIFICATE-----\nTUlJQ2VydGlmaWNhdGU=\n-----END " + "CERTIFICATE-----\n"
	text := "the certificate:\n" + block + logLines()

	bounded := bound(cleaned{}, text, 100)

	assert.True(t, strings.HasPrefix(bounded, "the certificate:\n"+block), bounded[:200])
}
