package patterns

import (
	"math"
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

const (
	// randomLength is the length from which a token that looks generated is taken for a secret.
	randomLength = 24
	// randomEntropy is the entropy, in bits a character, from which a token reads as generated
	// rather than written: a random token of 24 characters of base62 has about 4.3, a word or an
	// identifier less than 4.
	randomEntropy = 4.0
)

// redactRandomTokens redacts the tokens that look generated, whatever names them or not: 24
// characters of base64 or more, of three kinds at least among upper case letters, lower case
// letters, digits and the symbols of base64, of a high entropy, and not of words. It keeps what
// looks generated and is no secret: a hash or an id in hexadecimal (a commit, a digest, a UUID), the
// hash of an integrity (sha512-…) or of go.sum (h1:…), a path of words. The rule of last resort,
// for the secrets of the formats no other rule knows.
func redactRandomTokens(text string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(text); {
		if !tokenChar(text[i]) {
			i++
			continue
		}
		start := i
		for i < len(text) && tokenChar(text[i]) {
			i++
		}
		end := i
		for i < len(text) && text[i] == '=' && i-end < 2 {
			i++
		}
		if end-start < randomLength {
			continue
		}
		for _, s := range randomSpans(text, start, end) {
			b.WriteString(text[last:s[0]])
			b.WriteString(capture.Marker("random secret"))
			last = s[1]
			if s[1] == end {
				last = i
			}
		}
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// tokenChar reports whether c may be part of a token of base64, standard or for URLs.
func tokenChar(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '+' || c == '/' || c == '_' || c == '-'
}

// randomSpans returns where the generated tokens are in the token from start to end of text: the
// token whole, or, for a path whose segments are mostly words, each segment that looks generated.
func randomSpans(text string, start, end int) [][2]int {
	token := text[start:end]
	if hashed(text, start) {
		return nil
	}
	segments := strings.Split(token, "/")
	if len(segments) > 1 && wordySegments(segments) {
		var spans [][2]int
		pos := start
		for _, s := range segments {
			if len(s) >= randomLength && generated(s) {
				spans = append(spans, [2]int{pos, pos + len(s)})
			}
			pos += len(s) + 1
		}
		return spans
	}
	if generated(token) {
		return [][2]int{{start, end}}
	}
	return nil
}

// hashed reports whether the token that starts at start of text is a hash an integrity or go.sum
// names: sha512-…, h1:….
func hashed(text string, start int) bool {
	token := text[start:]
	for _, prefix := range []string{"sha1-", "sha256-", "sha384-", "sha512-"} {
		if strings.HasPrefix(token, prefix) {
			return true
		}
	}
	return strings.HasSuffix(text[:start], "h1:")
}

// wordySegments reports whether most of the segments of a path are words: of lower case letters
// and digits, a capital first (Users, README), or words of camelCase.
func wordySegments(segments []string) bool {
	words := 0
	for _, s := range segments {
		if s == "" || pathWord.MatchString(s) || len(s) >= 8 && wordy(s) {
			words++
		}
	}
	return 2*words > len(segments)
}

// pathWord is a segment of a path of lower case letters and digits, a capital first, or of upper
// case letters.
var pathWord = regexp.MustCompile(`^(?:[A-Z]?[a-z0-9_-]+|[A-Z0-9_-]+)$`)

// generated reports whether token looks generated: not of hexadecimal digits and separators alone,
// of three kinds of characters at least, of a high entropy, and not of words.
func generated(token string) bool {
	if strings.Trim(token, "0123456789abcdefABCDEF-_") == "" {
		return false
	}
	var upper, lower, digit, symbol bool
	for i := range len(token) {
		c := token[i]
		upper = upper || isUpper(c)
		lower = lower || isLower(c)
		digit = digit || isDigit(c)
		symbol = symbol || c == '+' || c == '/'
	}
	kinds := 0
	for _, k := range []bool{upper, lower, digit, symbol} {
		if k {
			kinds++
		}
	}
	return kinds >= 3 && entropy(token) >= randomEntropy && !wordy(token)
}

// entropy returns the entropy of the characters of s, in bits a character.
func entropy(s string) float64 {
	var counts [256]int
	for i := range len(s) {
		counts[s[i]]++
	}
	e := 0.0
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / float64(len(s))
			e -= p * math.Log2(p)
		}
	}
	return e
}

// wordy reports whether s reads as words: a short segment, or one whose letters lie mostly in
// parts that read as words (split at the changes of case of camelCase, at digits and at symbols),
// as an identifier or a path does and random letters do not.
func wordy(s string) bool {
	if len(s) < 8 {
		return true
	}
	letters, inWords := 0, 0
	for _, part := range letterParts(s) {
		letters += len(part)
		if readsAsWord(part) {
			inWords += len(part)
		}
	}
	return letters > 0 && 5*inWords >= 4*letters
}

// letterParts splits s into its parts of letters: at what is no letter, before an upper case
// letter after a lower case one, and before the last upper case letter of a run that a lower case
// one follows (HTTPServer is HTTP and Server).
func letterParts(s string) []string {
	var parts []string
	start := -1
	for i := 0; i <= len(s); i++ {
		if i == len(s) || !isLetter(s[i]) {
			if start >= 0 {
				parts = append(parts, s[start:i])
				start = -1
			}
			continue
		}
		boundary := start >= 0 && isUpper(s[i]) && (isLower(s[i-1]) || i+1 < len(s) && isLower(s[i+1]) && isUpper(s[i-1]))
		if boundary {
			parts = append(parts, s[start:i])
		}
		if start < 0 || boundary {
			start = i
		}
	}
	return parts
}

// readsAsWord reports whether part, of letters, reads as a word: of two letters or more, a vowel
// among them, and no run of five consonants.
func readsAsWord(part string) bool {
	if len(part) < 2 {
		return false
	}
	vowel, run := false, 0
	for i := range len(part) {
		if strings.IndexByte("aeiouyAEIOUY", part[i]) >= 0 {
			vowel, run = true, 0
			continue
		}
		run++
		if run >= 5 {
			return false
		}
	}
	return vowel
}
