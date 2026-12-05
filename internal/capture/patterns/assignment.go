package patterns

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/hubloo/remember/internal/capture"
)

// assignmentPattern finds a name given a value, in the forms of an environment, a shell, a YAML,
// JSON, INI or properties file, a command line and code: NAME=value, name: value, "name": "value",
// name = 'value', name := "value", 'name' => 'value', --name=value. The value is quoted, or runs to
// the first blank or delimiter, or is empty where a delimiter starts it. Text encoded in a JSON
// string reads the same: a quote may follow a backslash (\"password\": \"x\"), and the escape of a
// line break (\n) is one. A value that is not quoted is matched by its first character alone, and
// read to its end by bareEnd: a pattern would read a long word again at each name it holds.
var assignmentPattern = regexp.MustCompile(`(?m)(?:^|\\[nrt]|[^A-Za-z0-9_])` + quote +
	`(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)` + quote + `(?P<before>[ \t]*)(?P<sep>:=|=>|=|:)(?P<after>[ \t]*)` +
	`(?:\\"(?P<escaped>(?:[^"\\\r\n]|\\[^"])*)\\"|` + stringPrefix + `"(?P<double>(?:[^"\\\r\n]|\\.)*)"|` +
	stringPrefix + `'(?P<single>[^'\r\n]*)'|` +
	"`(?P<back>[^`\\r\\n]*)`" + `|(?P<bare>` + bareStart + `?))`)

const (
	// stringPrefix is what may open a string before its quote: the raw, bytes, unicode and format
	// strings of Python (r"x", b'x', rb"x"), the national, escape and Unicode strings of SQL (N'x',
	// E'x', U&'x'), the verbatim and interpolated strings of C# (@"x", $"x").
	stringPrefix = `(?:[bBrRuUfFnNeE]{1,2}|U&|[@$]{1,2})?`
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
	// An assignment has its separator: a text without any is spared the pattern.
	if !strings.ContainsAny(text, "=:") {
		return text
	}
	var b strings.Builder
	var ends wordEnds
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
		if m[2*bareGroup+1] > m[2*bareGroup] {
			m[2*bareGroup+1] = ends.of(&ends.bare, text, m[2*bareGroup+1], bareEnd)
			m[1] = m[2*bareGroup+1]
		}
		start, end, family, ok := assigned(text, m, &ends)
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

// head is the start of value that the checks of a value read, lookBack bytes at most.
func head(value string) string {
	return value[:min(len(value), lookBack)]
}

// wordEnds remembers the run of characters a scan last read to its end, the value of a variable or
// a bare one, so that a candidate whose value starts inside it ends where it does without reading
// it again: a long word holds many names (PASSWORD=$PASSWORD=$…, key=a&key=a&…).
type wordEnds struct {
	bare, variable [2]int
}

// of returns where the run of scan that holds start ends, from memo when start falls inside the
// run it holds, which it then holds.
func (e *wordEnds) of(memo *[2]int, text string, start int, scan func(string, int) int) int {
	if memo[0] <= start && start < memo[1] {
		return memo[1]
	}
	end := scan(text, start)
	*memo = [2]int{start, end}
	return end
}

// bareEnd returns where a value that is not quoted, read from pos, ends: at a blank, a quote, a
// delimiter, or the escape of a quote or of a line break.
func bareEnd(text string, pos int) int {
	for pos < len(text) {
		c := text[pos]
		if c == '\\' {
			if pos+1 < len(text) && strings.IndexByte(" \t\n\r\f\"'`nrt", text[pos+1]) < 0 {
				pos += 2
				continue
			}
			return pos
		}
		if strings.IndexByte(" \t\n\r\f\"'`,;&(){}[]<>", c) >= 0 {
			return pos
		}
		pos++
	}
	return len(text)
}

// assigned returns where the value of the candidate m is in text and the family of the secret it
// holds, or false when its name says no secret or its value is none.
func assigned(text string, m []int, ends *wordEnds) (start, end int, family string, ok bool) {
	name := text[m[2*nameGroup]:m[2*nameGroup+1]]
	family, strong := codeSecretName(name)
	if keyed(text, m) {
		family, strong = secretName(name)
	}
	// ${TOKEN:?unset} and ${TOKEN:-default} expand a variable of the shell rather than set it, and
	// the verdict of a test of Go names the test it passed (--- PASS: TestX/case).
	if family == "" || strings.HasSuffix(text[:m[2*nameGroup]], "${") ||
		name == "PASS" && strings.HasSuffix(text[:m[2*nameGroup]], "--- ") {
		return 0, 0, "", false
	}
	quoted := false
	start, end = m[2*bareGroup], m[2*bareGroup+1]
	for _, g := range quoteGroups {
		if m[2*g] >= 0 {
			start, end, quoted = m[2*g], m[2*g+1], true
		}
	}
	// A placeholder of documentation stands for a value: TOKEN=<your token>.
	if !quoted && placeholder.MatchString(text[start:]) {
		return 0, 0, "", false
	}
	if !quoted && variable(text, m) {
		end = ends.of(&ends.variable, text, start, variableEnd)
		// A long word holds many names, whose values run to its end: each is read up to lookBack
		// bytes, enough to tell a secret from code, so that the word costs its length once.
		value := head(text[start:end])
		ok = variableSecret(head(text[start:m[2*bareGroup+1]]), value, name) && (strong || opaque(value))
		return start, end, family, ok
	}
	if closer, opens := opensValue(text, m); !quoted && opens {
		end = valueEnd(text, start, closer)
		value := text[start:end]
		ok = holdsSecret(value, name) && !codeValue(value) && (strong || opaque(value))
		return start, end, family, ok
	}
	value := head(text[start:end])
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
	return start, end, family, bareSecret(text, start, end)
}

// keyed reports whether the name of the candidate m keys a datum rather than names a variable of
// code: a quoted key (JSON, a dict), or a name that starts its line and takes its value after a
// colon or an equal sign (YAML, an env file, TOML, an ini file), not after the := of Go.
func keyed(text string, m []int) bool {
	nameStart := m[2*nameGroup]
	if nameStart > 0 && strings.IndexByte("\"'`", text[nameStart-1]) >= 0 {
		return true
	}
	if text[m[2*sepGroup]:m[2*sepGroup+1]] == ":=" {
		return false
	}
	start := lineStart(text, nameStart)
	before := text[start:nameStart]
	if strings.TrimLeft(before, " \t") == "" {
		return true
	}
	// A name past lookBack on its line is no first word of it.
	if lineCut(text, start) {
		return false
	}
	if prefix := linePrefix.FindStringIndex(before); prefix != nil {
		before = before[prefix[1]:]
	}
	before = strings.TrimLeft(strings.TrimPrefix(strings.TrimLeft(before, " \t"), "- "), " \t")
	return before == "" || before == "export "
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

// secretName returns the family of the secrets a name that keys a datum holds (a key of a file of
// configuration or of JSON, a flag, an argument), and whether its every value is one, or no family
// when the name says no secret. Its last word says a secret of its own: a password, a secret, a
// token, a credential, a word that ends in one of them or in pass (dbpassword, clientsecret,
// identitytoken, SSHPASS, storepass), pw, a key of an API, of access, a secret or a private key;
// or a word before the value it names (SecretString). Any of its other words says it as well
// (API_KEY_OPENAI, token_github, db_password_main, DB_PASSWORD_TEST). The qualifiers that only say which of several secrets it is
// end it (DB_PASSWORD_PROD, JWT_SECRET_V2, ADMIN_PASSWORD2). A last word that says something about
// the secret rather than holds it (its file, its name, its length, its type, its lifetime) makes a
// name of no secret; a key of any other kind is a secret only when its value looks like one
// (cache_key, sort_key).
func secretName(name string) (family string, strong bool) {
	return nameSecret(name, true)
}

// codeSecretName returns what secretName does for a name of code, a variable or a field: one in
// camelCase whose last word names a thing of code holds that thing, whatever its other words say
// (credentialStr, typeClientKeyExchange, userAuthGSSAPITokenReq). A name of another form reads as
// a key does (DB_PASSWORD_TEST, dbPasswordMain).
func codeSecretName(name string) (family string, strong bool) {
	return nameSecret(name, false)
}

// nameSecret returns what secretName does, reading the words before the last of a name in camelCase
// whose last word names a thing of code only when keyed.
func nameSecret(name string, keyed bool) (family string, strong bool) {
	words := nameWords(name)
	last := len(words) - 1
	if last > 0 && aboutSecret[words[last]] {
		return "", false
	}
	switch words[last] {
	case "pat":
		return "token", true
	case "auth":
		// The auth of a Docker configuration and the _auth of .npmrc hold a user and a password in
		// base64, as basic_auth and the like do.
		return "credentials", true
	case "base":
		// The key Rails signs its sessions with.
		if strings.HasSuffix(strings.Join(words, " "), "secret key base") {
			return "key", true
		}
	}
	if family := secretWord(words, last); family != "" {
		return family, true
	}
	if last > 0 && secretValues[words[last]] {
		if family := secretWord(words, last-1); family != "" {
			return family, true
		}
	}
	if keyed || !camelCase(name) || !codeThings[words[last]] {
		for i := last - 1; i >= 0; i-- {
			if family := secretWord(words, i); family != "" {
				return family, true
			}
		}
	}
	// A public key and a publishable key are no secrets.
	if words[last] == "key" && (last == 0 || !publicKeys[words[last-1]]) {
		return "key", false
	}
	return "", false
}

// camelCase reports whether name runs its words together, each after the first starting with a
// capital (keyDerivator, v4Internal).
func camelCase(name string) bool {
	for i := 1; i < len(name); i++ {
		if isUpper(name[i]) && (isLower(name[i-1]) || isDigit(name[i-1])) {
			return true
		}
	}
	return false
}

// secretWord returns the family of the secret the word i of words says, or none.
func secretWord(words []string, i int) string {
	w := words[i]
	switch {
	case strings.HasSuffix(w, "password"), strings.HasSuffix(w, "passwd"), strings.HasSuffix(w, "pwd"),
		w == "passphrase", w == "pw", strings.HasSuffix(w, "pass") && !notPass[w]:
		return "password"
	case strings.HasSuffix(w, "secret"):
		return "secret"
	case strings.HasSuffix(w, "token"):
		return "token"
	case w == "credential", w == "credentials":
		return "credentials"
	case w == "apikey", w == "accesskey", w == "secretkey", w == "privatekey":
		return "key"
	case w == "key" && i > 0 && strongKeys[words[i-1]]:
		return "key"
	}
	return ""
}

var (
	// strongKeys are the words before key that make it a secret of its own: a key of an API, of
	// access, a secret or a private key, the key of a license.
	strongKeys = map[string]bool{
		"api": true, "access": true, "secret": true, "private": true, "auth": true, "client": true,
		"encryption": true, "signing": true, "master": true, "license": true,
	}
	// codeThings are the last words of a name of code that names what holds or makes a secret rather
	// than the secret: a string of it, a request, a deriver, an exchange, a handler.
	codeThings = map[string]bool{
		"str": true, "deriver": true, "derivator": true, "exchange": true, "label": true, "req": true,
		"request": true, "response": true, "resp": true, "scope": true, "traffic": true, "builder": true,
		"factory": true, "handler": true, "ctx": true, "context": true, "fn": true, "func": true,
		"callback": true, "err": true, "error": true, "ptr": true, "buf": true, "buffer": true,
		"cache": true, "mock": true, "test": true, "spec": true, "util": true, "helper": true,
	}
	// secretValues are the last words of a name that hold the value of the secret the word before
	// says (SecretString, SecretBinary of AWS).
	secretValues = map[string]bool{"string": true, "binary": true, "value": true}
	// publicKeys are the words before key that make it public.
	publicKeys = map[string]bool{"public": true, "publishable": true}
	// notPass are the words that end in pass and say no password.
	notPass = map[string]bool{
		"bypass": true, "compass": true, "encompass": true, "surpass": true, "overpass": true,
		"underpass": true, "trespass": true,
	}
	// aboutSecret are the last words of a name that says something about a secret rather than holds
	// it: where it is, what names it, its size, its type, its lifetime, how it is checked or given.
	aboutSecret = map[string]bool{
		"file": true, "files": true, "path": true, "paths": true, "dir": true, "name": true, "names": true,
		"id": true, "ids": true, "arn": true, "ref": true, "hash": true, "length": true, "len": true,
		"min": true, "max": true, "count": true, "size": true, "limit": true, "usage": true, "budget": true,
		"type": true, "types": true, "format": true, "mode": true, "version": true, "ttl": true,
		"expiry": true, "expires": true, "expire": true, "expiration": true, "lifetime": true,
		"timeout": true, "seconds": true, "minutes": true, "hours": true, "days": true, "url": true,
		"urls": true, "uri": true, "endpoint": true, "header": true, "env": true, "stdin": true,
		"policy": true, "prompt": true, "label": true, "hint": true, "field": true, "param": true,
		"prefix": true, "regex": true, "pattern": true, "provider": true, "store": true, "manager": true,
		"enabled": true, "required": true,
	}
)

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

// holdsSecret reports whether value may be a secret at all: a letter of any script or a digit,
// not a reference to one, not a marker of a secret redacted already, not the label of the name
// (password: "Password").
func holdsSecret(value, name string) bool {
	if !strings.ContainsFunc(value, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
		return false
	}
	// A version is the value of a dependency whose name ends like one of a secret (jsonwebtoken).
	if reference(value) || strings.HasPrefix(value, "[redacted") || version.MatchString(value) {
		return false
	}
	words := nameWords(name)
	last := words[len(words)-1]
	// PWD and OLDPWD are working folders of a shell, which every dump of an environment holds; the
	// PWD of an ODBC connection string is a password.
	if strings.HasSuffix(last, "pwd") && (strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~")) {
		return false
	}
	label := squash(value)
	return label != squash(name) && label != last
}

// bareSecret reports whether an unquoted value, inside a line, is a secret rather than code: a
// type, a call, a field of an object or a variable is not. A plain word stays unless it holds a
// digit: password=password in the arguments of a call, password: hash, in an object.
func bareSecret(text string, start, end int) bool {
	value := head(text[start:end])
	if value == "" || end < len(text) && strings.IndexByte("([{<", text[end]) >= 0 {
		return false
	}
	if dottedPath.MatchString(value) {
		return false
	}
	return !identifier.MatchString(value) || strings.ContainsFunc(value, func(c rune) bool { return '0' <= c && c <= '9' })
}

// opensValue reports whether the name of the candidate m starts its line or a string, so that its
// value is the rest of the line or of the string, whatever symbols it holds: password: Xy7(abc)!,
// "password: xK9&mP2q". It returns what closes the string the value sits in: the quote that opens
// a string the name starts, the quote of a JSON string the line sits in, or nothing for a line of
// its own. Only the prefix a search or a read gives the line, blanks, the dash of a YAML list and
// the quotes of the name come before it.
func opensValue(text string, m []int) (closer string, ok bool) {
	nameStart, nameEnd := m[2*nameGroup], m[2*nameGroup+1]
	lineStart, inString := lineOf(text, nameStart)
	before := text[lineStart:nameStart]
	cut := lineCut(text, lineStart)
	if !cut {
		if prefix := linePrefix.FindStringIndex(before); prefix != nil {
			before = before[prefix[1]:]
		}
	}
	q := ""
	switch {
	case strings.HasSuffix(before, `\"`):
		q = `\"`
	case before != "" && strings.IndexByte("\"'`", before[len(before)-1]) >= 0:
		q = before[len(before)-1:]
	}
	if q != "" && !strings.HasPrefix(text[nameEnd:], q) {
		return q, true
	}
	prefix := strings.TrimLeft(strings.TrimSuffix(before, q), " \t")
	prefix = strings.TrimLeft(strings.TrimPrefix(prefix, "- "), " \t")
	if prefix != "" || cut {
		return "", false
	}
	if inString {
		return `"`, true
	}
	return "", true
}

// valueEnd returns where the value that starts at start ends: at the end of its line, or of its
// string, which closer closes, before a comment and the blanks that precede it. A line ends at a
// newline or at its escape.
func valueEnd(text string, start int, closer string) int {
	end := len(text)
	for i := start; i < len(text); i++ {
		c := text[i]
		escapes := c == '\\' && i+1 < len(text)
		if c == '\n' || c == '\r' || escapes && (text[i+1] == 'n' || text[i+1] == 'r') ||
			closer == `\"` && escapes && text[i+1] == '"' ||
			len(closer) == 1 && c == closer[0] && (i == start || text[i-1] != '\\') ||
			c == '#' && (i == start || text[i-1] == ' ' || text[i-1] == '\t') {
			end = i
			break
		}
	}
	for end > start && (text[end-1] == ' ' || text[end-1] == '\t') {
		end--
	}
	return end
}

// codeValue reports whether value, the rest of a line or of a string after a name that says
// secret, has the shape of code rather than of a secret: a call of a function whose name holds no
// digit, a path to a field or an element, a word of a type or a constant, a type then a default
// that is code, or a type of words that a comma or a semicolon ends.
func codeValue(value string) bool {
	return codeShape(value, true)
}

// codeShape reports what codeValue does, reading the default after a type only when typed: once,
// so that a value that holds many signs is read twice at most.
func codeShape(value string, typed bool) bool {
	v := strings.TrimRight(value, ",;")
	terminated := len(v) < len(value)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "await "), "new ")
	if plainWords[strings.ToLower(v)] || call.MatchString(v) || expression.MatchString(v) {
		return true
	}
	if !typed {
		return terminated && typeWords.MatchString(v)
	}
	if d := typedDefault.FindStringSubmatch(v); d != nil {
		return d[1] == `""` || d[1] == "''" || codeShape(d[1], false)
	}
	return terminated && typeWords.MatchString(v)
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
	// linePrefix is what a search or a read prints before a line of a file: its path and its number
	// (grep -n, rg, a line of context), its number alone (cat -n, a read), or its path alone (grep of
	// several files).
	linePrefix = regexp.MustCompile(`^[ \t]*(?:(?:[^\s:]+[:-])?[0-9]+[\t:\x{2192}-]|[^\s:]+\.[A-Za-z0-9]+:)`)
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// version is a version of a package or a range of them: 1.2.3, ^9.0.2, ~1.2, >=2.0.0-rc.1.
	version    = regexp.MustCompile(`^[\^~>=<]*v?[0-9]+(?:\.[0-9x*]+){1,3}(?:[-+][0-9A-Za-z.-]+)?$`)
	dottedPath = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)+$`)
	// call is a call of a function whose name holds no digit, whole or up to its quoted argument.
	call = regexp.MustCompile(`^[A-Za-z_$][A-Za-z_$.]*\((?:.*\)[;,]?)?$`)
	// placeholder starts with a placeholder of documentation: <your token>, <password>.
	placeholder = regexp.MustCompile(`^<[^<>\n]*>`)
	// expression is a path to a field or an element whose first name holds no digit:
	// request.form['password'], ENV['TOKEN'], self.token.
	expression = regexp.MustCompile(`^[A-Za-z_$][A-Za-z_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*|\[[^\]\n]*\])+$`)
	// typeWords is a type of words without digits: String, Option<String>, string | null, []byte.
	typeWords = regexp.MustCompile(`^[\[\]*&]*[A-Za-z_][A-Za-z_.]*(?:<[A-Za-z_., <>\[\]|*&?]*>|\[[A-Za-z_., \[\]|]*\])?` +
		`(?:\[\])*\??(?:[ \t]*\|[ \t]*[A-Za-z_][A-Za-z_.<>\[\]]*)*$`)
	// typedDefault is a type of a field then its default: str = Field(default=None).
	typedDefault = regexp.MustCompile(`^[A-Za-z_][A-Za-z_.]*(?:\[[A-Za-z_., \[\]|]*\])?` +
		`(?:[ \t]*\|[ \t]*[A-Za-z_][A-Za-z_.]*(?:\[[A-Za-z_., \[\]|]*\])?)*[ \t]*=[ \t]*(.+)$`)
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
