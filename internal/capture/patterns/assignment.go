package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// assignmentPattern finds a name given a value, in the forms of an environment, a shell, a YAML,
// JSON, INI or properties file, a command line and code: NAME=value, name: value, "name": "value",
// name = 'value', name := "value", 'name' => 'value', --name=value. The value is quoted, or runs to
// the first blank or delimiter. Text encoded in a JSON string reads the same: a quote may follow a
// backslash (\"password\": \"x\"), and the escape of a line break (\n) is one.
var assignmentPattern = regexp.MustCompile(`(?m)(?:^|\\[nrt]|[^A-Za-z0-9_])` + quote +
	`(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)` + quote + `(?P<before>[ \t]*)(?P<sep>:=|=>|=|:)(?P<after>[ \t]*)` +
	`(?:\\"(?P<escaped>(?:[^"\\\r\n]|\\[^"])*)\\"|"(?P<double>(?:[^"\\\r\n]|\\.)*)"|'(?P<single>[^'\r\n]*)'|` +
	"`(?P<back>[^`\\r\\n]*)`" + `|(?P<bare>` + bareStart + bareChar + `*))`)

const (
	// quote is the quote that may open or close a name, escaped in a JSON string or not.
	quote = `(?:\\?["'` + "`" + `])?`
	// bareStart and bareChar are the first and the next characters of a value that is not quoted:
	// not a blank, a quote, a delimiter, nor the escape of a quote or of a line break.
	bareStart = `(?:[^\s"'` + "`" + `,;&(){}\[\]<>=:\\]|\\[^\s"'` + "`" + `nrt])`
	bareChar  = `(?:[^\s"'` + "`" + `,;&(){}\[\]<>\\]|\\[^\s"'` + "`" + `nrt])`
)

var (
	nameGroup   = assignmentPattern.SubexpIndex("name")
	beforeGroup = assignmentPattern.SubexpIndex("before")
	sepGroup    = assignmentPattern.SubexpIndex("sep")
	afterGroup  = assignmentPattern.SubexpIndex("after")
	bareGroup   = assignmentPattern.SubexpIndex("bare")
	quoteGroups = []int{
		assignmentPattern.SubexpIndex("escaped"),
		assignmentPattern.SubexpIndex("double"),
		assignmentPattern.SubexpIndex("single"),
		assignmentPattern.SubexpIndex("back"),
	}
)

// redactAssignments redacts the value given to a name that says secret: a password, a secret, a
// token, a key of an API. Code gives such names values that are no secret (a variable, a call, a
// type), which stay, so that ordinary code reads the same. It searches again from the value of a
// candidate it leaves, rather than from its end, so that an assignment inside the value of
// another (url: token=…) is not passed over.
func redactAssignments(text string) string {
	var b strings.Builder
	last := 0
	for pos := 0; pos < len(text); {
		m := assignmentPattern.FindStringSubmatchIndex(text[pos:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += pos
			}
		}
		start, end, family, ok := assigned(text, m)
		if !ok {
			pos = m[2*afterGroup+1]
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

// assigned returns where the value of the candidate m is in text and the family of the secret it
// holds, or false when its name says no secret or its value is none.
func assigned(text string, m []int) (start, end int, family string, ok bool) {
	name := text[m[2*nameGroup]:m[2*nameGroup+1]]
	family, strong := secretName(name)
	// ${TOKEN:?unset} and ${TOKEN:-default} expand a variable of the shell rather than set it.
	if family == "" || strings.HasSuffix(text[:m[2*nameGroup]], "${") {
		return 0, 0, "", false
	}
	quoted := false
	start, end = m[2*bareGroup], m[2*bareGroup+1]
	for _, g := range quoteGroups {
		if m[2*g] >= 0 {
			start, end, quoted = m[2*g], m[2*g+1], true
		}
	}
	if !quoted && variable(text, m) {
		end = variableEnd(text, start)
		value := text[start:end]
		ok = variableSecret(text[start:m[2*bareGroup+1]], value, name) && (strong || opaque(value))
		return start, end, family, ok
	}
	value := text[start:end]
	if !holdsSecret(value, name) || plainWords[strings.ToLower(value)] {
		return 0, 0, "", false
	}
	// A key of any kind is a secret only when its value looks like one: a name ending in key is
	// as often the key of a cache, a sort or a map.
	if !strong {
		return start, end, family, opaque(value)
	}
	if quoted {
		return start, end, family, true
	}
	return start, end, family, bareSecret(text, m, start, end)
}

// variable reports whether the candidate m sets a variable of an environment or a flag, NAME=value
// with no blank around its sign, rather than a keyword argument of a call, f(password=pw); a name
// that starts a string, f("PASSWORD=x"), sets one.
func variable(text string, m []int) bool {
	if text[m[2*sepGroup]:m[2*sepGroup+1]] != "=" || m[2*beforeGroup] != m[2*beforeGroup+1] ||
		m[2*afterGroup] != m[2*afterGroup+1] {
		return false
	}
	prev := text[:m[2*nameGroup]]
	if prev != "" && strings.ContainsAny(prev[len(prev)-1:], "\"'`") {
		return true
	}
	prev = strings.TrimRight(prev, " \t")
	return prev == "" || !strings.ContainsAny(prev[len(prev)-1:], "(,")
}

// variableEnd returns where the value of a variable that starts at start ends: a shell reads it to
// the first blank, whatever symbols it holds (DB_PASSWORD=xK9&mP2q); a quote closes the string it
// sits in, and so does a quote or a line break escaped in a JSON string.
func variableEnd(text string, start int) int {
	for i := start; i < len(text); i++ {
		c := text[i]
		if strings.IndexByte(" \t\n\r\v\f\"'`", c) >= 0 ||
			c == '\\' && i+1 < len(text) && strings.IndexByte("\"'`nrt", text[i+1]) >= 0 {
			return i
		}
	}
	return len(text)
}

// variableSecret reports whether value, the value of a variable to the first blank, is a secret
// rather than code: a reference to another, a field (e.token) or a call (getToken()) is not. word
// is its start up to the first delimiter.
func variableSecret(word, value, name string) bool {
	return holdsSecret(value, name) && !plainWords[strings.ToLower(value)] &&
		!dottedPath.MatchString(word) && !call.MatchString(value)
}

// secretName returns the family of the secrets a name holds, and whether its every value is one,
// or no family when the name says no secret. Its last word decides, past the qualifiers that only
// say which of several secrets it is (DB_PASSWORD_PROD, JWT_SECRET_V2, ADMIN_PASSWORD2), and a
// word that ends in password, secret or token says it glued to another (dbpassword, clientsecret,
// identitytoken): DB_PASSWORD, clientSecret, github.token, x-api-key.
func secretName(name string) (family string, strong bool) {
	words := nameWords(name)
	last := words[len(words)-1]
	switch {
	case strings.HasSuffix(last, "password"), strings.HasSuffix(last, "passwd"), last == "passphrase", last == "pass",
		last == "pwd":
		return "password", true
	case strings.HasSuffix(last, "secret"):
		return "secret", true
	case strings.HasSuffix(last, "token"), last == "pat":
		return "token", true
	case last == "credentials", last == "auth":
		// The auth of a Docker configuration and the _auth of .npmrc hold a user and a password in
		// base64, as basic_auth and the like do.
		return "credentials", true
	case last == "apikey", last == "accesskey", last == "secretkey", last == "privatekey":
		return "key", true
	case last == "base":
		// The key Rails signs its sessions with.
		if strings.HasSuffix(strings.Join(words, " "), "secret key base") {
			return "key", true
		}
	case last == "key":
		if len(words) > 1 {
			switch words[len(words)-2] {
			case "api", "access", "secret", "private", "auth", "client", "encryption", "signing", "master", "license":
				return "key", true
			case "public", "publishable":
				return "", false
			}
		}
		return "key", false
	}
	return "", false
}

// nameWords are the words of a name without the qualifiers that end it, nor the digits that end
// its last word: DB_PASSWORD_PROD, JWT_SECRET_V2 and ADMIN_PASSWORD2 end in password, secret and
// password.
func nameWords(name string) []string {
	words := words(name)
	for len(words) > 1 && qualifier(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	if last := strings.TrimRight(words[len(words)-1], "0123456789"); last != "" {
		words[len(words)-1] = last
	}
	return words
}

// qualifier reports whether word, the last of a name, says which of several secrets the name
// holds rather than what it holds: a number, a version, an environment, an age, a role.
func qualifier(word string) bool {
	if strings.Trim(word, "0123456789") == "" || word[0] == 'v' && len(word) > 1 && strings.Trim(word[1:], "0123456789") == "" {
		return true
	}
	return qualifiers[word]
}

var qualifiers = map[string]bool{
	"prod": true, "production": true, "staging": true, "stage": true, "dev": true, "development": true,
	"test": true, "live": true, "local": true, "old": true, "new": true, "primary": true,
	"secondary": true, "ro": true, "rw": true, "backup": true,
}

// words splits a name into its lower case words, at its separators and at the changes of case of
// camelCase and PascalCase: APIKey is api and key.
func words(name string) []string {
	var words []string
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			words = append(words, word.String())
			word.Reset()
		}
	}
	for i := range len(name) {
		c := name[i]
		if c == '_' || c == '-' || c == '.' {
			flush()
			continue
		}
		if isUpper(c) && i > 0 {
			prev := name[i-1]
			nextLower := i+1 < len(name) && isLower(name[i+1])
			if isLower(prev) || isDigit(prev) || (isUpper(prev) && nextLower) {
				flush()
			}
		}
		word.WriteByte(toLower(c))
	}
	flush()
	if words == nil {
		return []string{""}
	}
	return words
}

// holdsSecret reports whether value may be a secret at all: not empty, not a reference to one,
// not a marker of a secret redacted already, not the label of the name (password: "Password").
func holdsSecret(value, name string) bool {
	if !strings.ContainsFunc(value, func(c rune) bool { return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' }) {
		return false
	}
	// A version is the value of a dependency whose name ends like one of a secret (jsonwebtoken).
	if reference(value) || strings.HasPrefix(value, "[redacted") || version.MatchString(value) {
		return false
	}
	words := nameWords(name)
	last := words[len(words)-1]
	// PWD is the working folder of a shell, which every dump of an environment holds; the PWD of
	// an ODBC connection string is a password.
	if last == "pwd" && (strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~")) {
		return false
	}
	label := squash(value)
	return label != squash(name) && label != last
}

// bareSecret reports whether an unquoted value is a secret rather than code: a type, a call, a
// field of an object or a variable is not. A plain word stays unless it holds a digit or fills its
// line: password=password in the arguments of a call, password: hash, in an object, but not
// password: hunter alone on its line.
func bareSecret(text string, m []int, start, end int) bool {
	value := text[start:end]
	if end < len(text) && strings.IndexByte("([{<", text[end]) >= 0 {
		return false
	}
	if dottedPath.MatchString(value) {
		return false
	}
	if !identifier.MatchString(value) || strings.ContainsFunc(value, func(c rune) bool { return '0' <= c && c <= '9' }) {
		return true
	}
	return startsLine(text, m[2*nameGroup]) && endsLine(text, end)
}

// startsLine reports whether only blanks, an opening quote or the dash of a YAML list come before
// pos on its line, which a newline or its escape in a JSON string starts.
func startsLine(text string, pos int) bool {
	line := text[:pos]
	if i := strings.LastIndexByte(line, '\n'); i >= 0 {
		line = line[i+1:]
	}
	if i := strings.LastIndex(line, `\n`); i >= 0 {
		line = line[i+2:]
	}
	line = strings.TrimLeft(line, " \t")
	line = strings.TrimPrefix(line, "- ")
	return strings.TrimLeft(line, " \t\"'`") == ""
}

// endsLine reports whether only blanks or a comment come after pos on its line, which a newline or
// its escape in a JSON string ends.
func endsLine(text string, pos int) bool {
	rest := strings.TrimLeft(text[pos:], " \t")
	return rest == "" || strings.IndexByte("\n\r#", rest[0]) >= 0 ||
		strings.HasPrefix(rest, `\n`) || strings.HasPrefix(rest, `\r`)
}

// opaque reports whether value reads as a generated secret rather than words: long, without
// blanks, with letters and digits.
func opaque(value string) bool {
	if len(value) < 16 || strings.ContainsAny(value, " \t") {
		return false
	}
	var letter, digit bool
	for i := range len(value) {
		letter = letter || isLetter(value[i])
		digit = digit || isDigit(value[i])
	}
	return letter && digit
}

// squash is value in lower case without its separators, to compare a label with a name.
func squash(value string) string {
	return strings.Map(func(c rune) rune {
		switch c {
		case '_', '-', '.', ' ':
			return -1
		}
		return c
	}, strings.ToLower(value))
}

var (
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// version is a version of a package or a range of them: 1.2.3, ^9.0.2, ~1.2, >=2.0.0-rc.1.
	version    = regexp.MustCompile(`^[\^~>=<]*v?[0-9]+(?:\.[0-9x*]+){1,3}(?:[-+][0-9A-Za-z.-]+)?$`)
	dottedPath = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)+$`)
	// call is a call of a function whose name holds no digit, whole or up to its quoted argument.
	call = regexp.MustCompile(`^[A-Za-z_$][A-Za-z_$.]*\((?:.*\)[;,]?)?$`)
	// plainWords are the values code and configuration give a name that are types, constants or
	// modes, never secrets: password: string, secret: false, id-token: write, the credentials of
	// fetch, the schemes of an authentication.
	plainWords = map[string]bool{
		"any": true, "auto": true, "basic": true, "bearer": true, "bool": true, "boolean": true,
		"bytes": true, "default": true, "digest": true, "disabled": true, "double": true,
		"enabled": true, "false": true, "float": true, "include": true, "inherit": true, "int": true,
		"integer": true, "nil": true, "no": true, "none": true, "null": true, "number": true,
		"object": true, "off": true, "omit": true, "on": true, "optional": true, "read": true,
		"required": true, "same-origin": true, "secretstr": true, "secretstring": true, "str": true,
		"string": true, "true": true, "undefined": true, "unknown": true, "void": true,
		"write": true, "yes": true,
	}
)

func isUpper(c byte) bool { return 'A' <= c && c <= 'Z' }
func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func toLower(c byte) byte {
	if isUpper(c) {
		return c + 'a' - 'A'
	}
	return c
}
