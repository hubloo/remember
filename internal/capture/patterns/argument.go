package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// argName is a quoted name of an argument, a flag among them.
const argName = `-{0,2}[A-Za-z_][A-Za-z0-9_.-]*`

// argumentPattern finds a quoted name then a quoted value, after a comma (the arguments of a call:
// define('DB_PASSWORD', 'x'), os.getenv("SECRET_KEY", "x"), headers.set("X-Api-Key", "x"); the
// items of an array: ["--db-password", "x"]), or after the operator of a fallback, the name quoted
// or the field of an object (process.env.JWT_SECRET || 'x', ENV["API_TOKEN"] ?? "x",
// os.environ.get("DB_PASSWORD") or "x").
var argumentPattern = regexp.MustCompile(`(?:"(?P<double>` + argName + `)"|'(?P<single>` + argName + `)'|` +
	`\\"(?P<escaped>` + argName + `)\\"|\.(?P<field>[A-Za-z_][A-Za-z0-9_]*))` +
	`(?P<close>[ \t]*[)\]])?[ \t]*(?P<sep>,|\|\||\?\?|\bor\b)[ \t]*` +
	`(?:"(?P<vdouble>(?:[^"\\\n]|\\[^"\n])*)"|'(?P<vsingle>[^'\n]*)'|\\"(?P<vescaped>(?:[^"\\\n]|\\[^"\n])*)\\"|` +
	"`(?P<vback>[^`\\n]*)`)")

var (
	argFieldGroup  = argumentPattern.SubexpIndex("field")
	argCloseGroup  = argumentPattern.SubexpIndex("close")
	argSepGroup    = argumentPattern.SubexpIndex("sep")
	argNameGroups  = []int{argumentPattern.SubexpIndex("double"), argumentPattern.SubexpIndex("single"), argumentPattern.SubexpIndex("escaped"), argFieldGroup}
	argValueGroups = []int{
		argumentPattern.SubexpIndex("vdouble"), argumentPattern.SubexpIndex("vsingle"),
		argumentPattern.SubexpIndex("vescaped"), argumentPattern.SubexpIndex("vback"),
	}
)

// redactArguments redacts the quoted value that follows a quoted name that says secret, as the next
// argument of a call or item of an array, or as the fallback of a variable. It searches again from
// the value of a candidate it leaves, which may be the name of the next (["-v", "--password", "x"]).
func redactArguments(text string) string {
	// The value is quoted and follows a separator: a text without both holds none.
	if !strings.ContainsAny(text, "\"'`") || !strings.ContainsAny(text, ",|?") && !strings.Contains(text, "or") {
		return text
	}
	var b strings.Builder
	last := 0
	for pos := 0; pos < len(text); {
		m := argumentPattern.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += pos
			}
		}
		start, end, family, ok := argued(text, m)
		if !ok {
			pos = m[2*argSepGroup+1]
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

// argued returns where the value of the candidate m is in text and the family of its secret, or
// false when it holds none. A comma follows a quoted name alone, not a call closed after it, nor
// the value of a key ("kind": "Secret", "data": …).
func argued(text string, m []int) (start, end int, family string, ok bool) {
	sep := text[m[2*argSepGroup]:m[2*argSepGroup+1]]
	before := strings.TrimRight(text[:m[0]], " \t")
	if sep == "," && (m[2*argFieldGroup] >= 0 || m[2*argCloseGroup] >= 0 ||
		strings.HasSuffix(before, ":") || strings.HasSuffix(before, "=")) {
		return 0, 0, "", false
	}
	name := ""
	for _, g := range argNameGroups {
		if m[2*g] >= 0 {
			name = strings.TrimLeft(text[m[2*g]:m[2*g+1]], "-")
		}
	}
	// A quoted name keys its value; a field is a name of code.
	family, strong := secretName(name)
	if m[2*argFieldGroup] >= 0 {
		family, strong = codeSecretName(name)
	}
	if family == "" {
		return 0, 0, "", false
	}
	for _, g := range argValueGroups {
		if m[2*g] >= 0 {
			start, end = m[2*g], m[2*g+1]
		}
	}
	value := text[start:end]
	// A flag after a comma is the next argument, not a value: ["sshpass", "-p", "x"].
	if !holdsSecret(value, name) || plainWords[strings.ToLower(value)] || sep == "," && flagLike(value) {
		return 0, 0, "", false
	}
	return start, end, family, strong || opaque(value)
}

// flagLike reports whether value reads as a flag rather than a secret that starts with a dash: a
// dash and a letter (-p, -P), or dashes and words of lower case letters (-rf, --db-host).
func flagLike(value string) bool {
	if len(value) < 2 || value[0] != '-' {
		return false
	}
	if len(value) == 2 {
		return isLetter(value[1])
	}
	rest := strings.TrimLeft(value, "-")
	return len(value)-len(rest) <= 2 && rest != "" && strings.Trim(rest, "abcdefghijklmnopqrstuvwxyz-") == ""
}

// basicAuthPattern finds the password of a basic authentication given as a pair: the auth of
// requests (auth=('admin', 'x')), HTTPBasicAuth('admin', 'x'), SetBasicAuth("admin", "x").
var basicAuthPattern = regexp.MustCompile(`(?i)(?:\bauth[ \t]*=[ \t]*\(|basicauth[ \t]*\()[ \t]*(?:"[^"\n]*"|'[^'\n]*')` +
	`[ \t]*,[ \t]*(?:"([^"\n]*)"|'([^'\n]*)')`)

// redactBasicAuth redacts the password of a basic authentication given as a pair.
var redactBasicAuth = rule{re: basicAuthPattern, secret: func(text string, m []int) (int, int, string, bool) {
	g := 1
	if m[2] < 0 {
		g = 2
	}
	value := text[m[2*g]:m[2*g+1]]
	return m[2*g], m[2*g+1], "password", value != "" && !reference(value)
}}.redact
