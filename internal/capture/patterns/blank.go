package patterns

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/hubloo/remember/internal/capture"
)

// blankPattern finds a name given a value after blanks alone, or after is or was: a .netrc
// (password x), a table of vault (token   hvs.x), fish (set -gx DB_PASSWORD x), npm config set,
// prose (my db password is x). A name a dash starts is a flag, read by its own rule, and one a
// slash or a dot starts is the end of a path (example.com/app/auth 0.4s). The value is bare, or
// quoted where any value is a secret (set -gx DB_PASSWORD "x").
var blankPattern = regexp.MustCompile("(?:^|[\\s:\"'`(\\[{,;|&])(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)[ \\t]+" +
	"(?:(?:is|was|IS|WAS)[ \\t]+)?(?:\"(?P<double>[^\"\\n]*)\"|'(?P<single>[^'\\n]*)'|(?P<value>[^\\s\"'`]+))")

var (
	blankNameGroup   = blankPattern.SubexpIndex("name")
	blankValueGroup  = blankPattern.SubexpIndex("value")
	blankQuoteGroups = []int{blankPattern.SubexpIndex("double"), blankPattern.SubexpIndex("single")}
)

// blankValue returns where the value of the candidate m is, inside its quotes, and whether they
// quote it.
func blankValue(m []int) (start, end int, quoted bool) {
	for _, g := range blankQuoteGroups {
		if m[2*g] >= 0 {
			return m[2*g], m[2*g+1], true
		}
	}
	return m[2*blankValueGroup], m[2*blankValueGroup+1], false
}

// redactBlankAssignments redacts the value a name that says a secret of its own (a password, a
// secret, a token) gives after blanks. Prose and code put such a name before a word too, so the
// value is a secret only when it holds a digit or a symbol, and is no code: a type, a call, a path
// to a field, a reference, what a bracket or a pointer starts. In the places that give a name its
// value this way, any value is a secret.
// It searches again from the value of a candidate it leaves, which may be the name of the next
// (npm config set //host/:_authToken x).
func redactBlankAssignments(text string) string {
	var b strings.Builder
	last := 0
	line := netrcReader{text: text}
	for pos := 0; pos < len(text); {
		m := blankPattern.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += pos
			}
		}
		start, end, family, ok := blankAssigned(text, m, &line)
		if !ok {
			pos, _, _ = blankValue(m)
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(capture.Marker(family))
		last, pos = end, end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// blankAssigned returns where the value of the candidate m is in text, and the family of its
// secret, or false when it holds none. Prose writes the words of a name apart (my api key is x):
// a key after one of the words that make it a secret is one; a key of another kind is a secret
// only when its value looks generated. A name is one of code (typeClientKeyExchange uint8), but
// where any value is a secret, where it keys one (set -gx dbPasswordTest x).
func blankAssigned(text string, m []int, line *netrcReader) (start, end int, family string, ok bool) {
	name := text[m[2*blankNameGroup]:m[2*blankNameGroup+1]]
	family, strong := codeSecretName(name)
	if family == "" && camelCase(name) && anyValueAfter(text, m[2*blankNameGroup], line) {
		family, strong = secretName(name)
	}
	if family == "" || insideMarker(text, m[2*blankNameGroup]) {
		return 0, 0, "", false
	}
	strong = strong || family == "key" && strongKeys[wordBefore(text, m[2*blankNameGroup])]
	start, end, quoted := blankValue(m)
	if quoted {
		// A quoted value is one only where any value is a secret.
		value := text[start:end]
		ok = strong && holdsSecret(value, name) && anyValue(text, m[2*blankNameGroup], name, line)
		return start, end, family, ok
	}
	value, stops := proseValue(text, start, end)
	if value == "" || !holdsSecret(value, name) || plainWords[strings.ToLower(value)] {
		return 0, 0, "", false
	}
	if !strong {
		return start, stops, family, opaque(value)
	}
	if anyValue(text, m[2*blankNameGroup], name, line) {
		return start, stops, family, true
	}
	return start, stops, family, proseSecret(value) && !onlyLetters(value) && !accentedWord(value)
}

// accentedWord reports whether value reads as a word of prose with accents: lower-case letters of
// the Latin script alone (the password is café, le token généré), which no name makes a secret. A
// word with accents and capitals, or of letters of another script, may be a password (Måneskjørt,
// Пароль): the rules of English know no word of those.
func accentedWord(value string) bool {
	return !strings.ContainsFunc(value, func(c rune) bool { return !unicode.Is(unicode.Latin, c) || !unicode.IsLower(c) })
}

// proseValue returns the value prose gives in text[start:end], and where its secret would end.
// Prose ends a value with a stop, a comma or a colon, which say nothing of it: the value is read
// without them, and a secret takes the bangs and the dots that end it.
func proseValue(text string, start, end int) (value string, stops int) {
	value = strings.TrimRight(text[start:end], ".,;:!?")
	if strings.HasSuffix(value, ")") && !strings.Contains(value, "(") {
		value = value[:len(value)-1]
	}
	stops = start + len(value)
	for stops < end && strings.IndexByte(".!", text[stops]) >= 0 {
		stops++
	}
	return value, stops
}

// proseSecret reports whether value, which prose or code gives a name that says a secret of its
// own, may be one rather than code: what a reference, a pointer or a bracket starts, a call, a
// path to a field without a digit are not.
func proseSecret(value string) bool {
	digit := strings.ContainsAny(value, "0123456789")
	return strings.IndexByte("([{<*&$%@#-", value[0]) < 0 && !call.MatchString(value) &&
		(digit || !dottedPath.MatchString(value) && !expression.MatchString(value))
}

// anyValue reports whether any value of the name at pos is a secret: where anyValueAfter says, or
// for the password of redis (requirepass x).
func anyValue(text string, pos int, name string, line *netrcReader) bool {
	return strings.EqualFold(name, "requirepass") || anyValueAfter(text, pos, line)
}

// anyValueAfter reports whether the name at pos comes where any value is a secret: after the set
// of fish and its flags (set -gx NAME x), the setenv of csh, the ENV of a Dockerfile, after the
// config set of npm, pnpm or yarn and the host the name is for (npm config set //host/:_authToken
// x), on a line of a .netrc (machine host login user password x), however long. It reads the
// words before the name rather than run a pattern over them, which each name of a long line would
// pay again.
func anyValueAfter(text string, pos int, line *netrcReader) bool {
	before := text[lineStart(text, pos):pos]
	words := strings.Fields(before)
	n := len(words)
	if n == 0 {
		return false
	}
	if !strings.HasSuffix(before, " ") && !strings.HasSuffix(before, "\t") {
		return strings.HasSuffix(before, ":") && n >= 4 && (endsWord(words[n-4], "npm") ||
			endsWord(words[n-4], "pnpm") || endsWord(words[n-4], "yarn")) && words[n-3] == "config" && words[n-2] == "set"
	}
	if line.netrc(pos) {
		return true
	}
	for n > 0 && len(words[n-1]) > 1 && words[n-1][0] == '-' && onlyLetters(words[n-1][1:]) {
		n--
	}
	return n > 0 && (endsWord(words[n-1], "set") || endsWord(words[n-1], "setenv") || words[n-1] == "ENV")
}

// netrcReader reads a text forward, as the candidates of a rule go, and tells whether a word of a
// .netrc (machine, login, default) came before a position on its line, however far: each byte is
// read once.
type netrcReader struct {
	text  string
	start int  // where the line of the last position starts
	read  int  // how far the text is read
	seen  bool // whether a word of a .netrc came on that line before read
}

// netrc reports whether a word of a .netrc came before pos on its line, pos past the last one
// asked.
func (r *netrcReader) netrc(pos int) bool {
	from := r.read
	for i := pos - 1; i >= r.read; i-- {
		if r.text[i] == '\n' || r.text[i] == 'n' && i > 0 && r.text[i-1] == '\\' {
			r.start, r.seen, from = i+1, false, i+1
			break
		}
	}
	// A word that straddles where the last reading stopped.
	from = max(r.start, from-len("machine"))
	for _, w := range []string{"machine", "login", "default"} {
		r.seen = r.seen || holdsWordIn(r.text, from, pos, w)
	}
	r.read = pos
	return r.seen
}

// endsWord reports whether field ends with word, after no letter, digit or underscore.
func endsWord(field, word string) bool {
	return strings.HasSuffix(field, word) && (len(field) == len(word) || !isWordByte(field[len(field)-len(word)-1]))
}

// holdsWordIn reports whether text holds word between from and to, after and before no letter,
// digit or underscore.
func holdsWordIn(text string, from, to int, word string) bool {
	for from < to {
		i := strings.Index(text[from:to], word)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(word)
		if (start == 0 || !isWordByte(text[start-1])) && (end == len(text) || !isWordByte(text[end])) {
			return true
		}
		from = start + 1
	}
	return false
}

// wordBefore returns the word of letters that comes before pos past blanks, in lower case.
func wordBefore(text string, pos int) string {
	before := strings.TrimRight(text[:pos], " \t")
	start := len(before)
	for start > 0 && isLetter(before[start-1]) {
		start--
	}
	return strings.ToLower(before[start:])
}

// longestMarker bounds the length of a Marker, whose families are a few words.
const longestMarker = 64

// insideMarker reports whether pos falls inside the Marker of a secret redacted already, whose
// family is words ([redacted aws secret key]), or inside DroppedOutput.
func insideMarker(text string, pos int) bool {
	start := max(0, pos-longestMarker)
	open := max(strings.LastIndex(text[start:pos], "[redacted "), strings.LastIndex(text[start:pos], "[dropped "))
	return open >= 0 && !strings.Contains(text[start+open:pos], "]")
}
