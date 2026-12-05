package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// blankPattern finds a name given a value after blanks alone, or after is or was: a .netrc
// (password x), a table of vault (token   hvs.x), fish (set -gx DB_PASSWORD x), npm config set,
// prose (my db password is x). A name a dash starts is a flag, read by its own rule, and one a
// slash or a dot starts is the end of a path (example.com/app/auth 0.4s).
var blankPattern = regexp.MustCompile("(?:^|[\\s:\"'`(\\[{,;|&])(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)[ \\t]+" +
	"(?:(?:is|was|IS|WAS)[ \\t]+)?(?P<value>[^\\s\"'`]+)")

var (
	blankNameGroup  = blankPattern.SubexpIndex("name")
	blankValueGroup = blankPattern.SubexpIndex("value")
	// anyValueBefore is what comes before a name whose value is a secret whatever it holds: the set
	// of fish, the config set of npm, a line of a .netrc.
	anyValueBefore = regexp.MustCompile(`\bset[ \t]+(?:-[A-Za-z]+[ \t]+)*$|\bnpm[ \t]+config[ \t]+set[ \t]+\S*:$|` +
		`\b(?:machine|login|default)\b.*[ \t]$`)
)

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
		start, end, family, ok := blankAssigned(text, m)
		if !ok {
			pos = m[2*blankValueGroup]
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
// secret, or false when it holds none.
func blankAssigned(text string, m []int) (start, end int, family string, ok bool) {
	name := text[m[2*blankNameGroup]:m[2*blankNameGroup+1]]
	family, strong := secretName(name)
	if !strong || insideMarker(text, m[2*blankNameGroup]) {
		return 0, 0, "", false
	}
	start, end = m[2*blankValueGroup], m[2*blankValueGroup+1]
	value := strings.TrimRight(text[start:end], ".,;:!?")
	if strings.HasSuffix(value, ")") && !strings.Contains(value, "(") {
		value = value[:len(value)-1]
	}
	end = start + len(value)
	if value == "" {
		return 0, 0, "", false
	}
	if !holdsSecret(value, name) || plainWords[strings.ToLower(value)] {
		return 0, 0, "", false
	}
	if anyValueBefore.MatchString(text[lineStart(text, m[2*blankNameGroup]):m[2*blankNameGroup]]) {
		return start, end, family, true
	}
	digit := strings.ContainsAny(value, "0123456789")
	if strings.IndexByte("([{<*&$%@#-", value[0]) >= 0 || call.MatchString(value) ||
		!digit && (dottedPath.MatchString(value) || expression.MatchString(value)) {
		return 0, 0, "", false
	}
	return start, end, family, !onlyLetters(value)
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

var (
	// kubernetesSecret finds the kind of a Secret of Kubernetes, in YAML or in JSON.
	kubernetesSecret = regexp.MustCompile(`(?m)^[ \t]*kind:[ \t]*Secret[ \t]*\r?$|"kind"[ \t]*:[ \t]*"Secret"`)
	// secretData starts the data of a Secret in YAML, at its indent.
	secretData = regexp.MustCompile(`^( *)(?:data|stringData):[ \t]*\r?$`)
	// secretEntry is an entry of the data of a Secret in YAML: its key, then its value.
	secretEntry = regexp.MustCompile(`^( +[^:\s]+:[ \t]*)(\S.*?)\r?$`)
	// secretDataJSON is the data of a Secret in JSON, and secretValueJSON a value of it.
	secretDataJSON  = regexp.MustCompile(`"(?:data|stringData)"[ \t]*:[ \t]*\{[^{}]*\}`)
	secretValueJSON = regexp.MustCompile(`("[^"\\]*"[ \t]*:[ \t]*)"(?:[^"\\]|\\.)*"`)
)

// redactKubernetesSecrets redacts every value of the data of a Secret of Kubernetes, whatever its
// key: a Secret holds nothing else in its data, and its keys name files and settings as often as
// secrets. It runs on a text that holds the kind of a Secret, and takes every data of it.
func redactKubernetesSecrets(text string) string {
	if !kubernetesSecret.MatchString(text) {
		return text
	}
	text = secretDataJSON.ReplaceAllStringFunc(text, func(data string) string {
		return secretValueJSON.ReplaceAllString(data, `$1"`+capture.Marker("secret")+`"`)
	})
	lines := strings.SplitAfter(text, "\n")
	dataIndent, blockIndent := -1, -1
	for i, l := range lines {
		body := strings.TrimRight(l, "\r\n")
		content := strings.TrimLeft(body, " ")
		indent := len(body) - len(content)
		if dataIndent >= 0 && content != "" && indent <= dataIndent {
			dataIndent, blockIndent = -1, -1
		}
		if blockIndent >= 0 && content != "" && indent <= blockIndent {
			blockIndent = -1
		}
		switch {
		case dataIndent < 0:
			if m := secretData.FindStringSubmatch(body); m != nil {
				dataIndent = len(m[1])
			}
		case blockIndent >= 0 && content != "":
			lines[i] = body[:indent] + capture.Marker("secret") + l[len(body):]
		default:
			m := secretEntry.FindStringSubmatchIndex(body)
			if m == nil {
				continue
			}
			value := body[m[4]:m[5]]
			if strings.Trim(value, "|>-+0123456789") == "" {
				blockIndent = indent
				continue
			}
			if !strings.HasPrefix(value, "[redacted") {
				lines[i] = body[:m[4]] + capture.Marker("secret") + body[m[5]:] + l[len(body):]
			}
		}
	}
	return strings.Join(lines, "")
}
