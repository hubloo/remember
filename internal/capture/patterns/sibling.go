package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

const (
	// keyQuote is the quote that may open or close a key or a name, escaped in a JSON string or not.
	keyQuote = `\\?["']?`
	// siblingValue is a value beside its name: quoted, or bare to a blank or a delimiter.
	siblingValue = `(?:\\?"(?P<vdouble>(?:[^"\\\n]|\\[^"\n])*)\\?"|'(?P<vsingle>[^'\n]*)'|(?P<vbare>[^\s,;{}\[\]"'\\]+))`
	// siblingName is the name of a variable, a setting or a cookie.
	siblingName = keyQuote + `(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)` + keyQuote
	// siblingNameKey and siblingValueKey are the keys of a name and of its value, then their
	// separator.
	siblingNameKey  = keyQuote + `(?i:name|key)` + keyQuote + `[ \t]*[:=][ \t]*`
	siblingValueKey = keyQuote + `(?i:value)` + keyQuote + `[ \t]*[:=][ \t]*`
	// longestBetween bounds what comes between a name and its value in one object or item: up to
	// that many characters but brackets, a blank, a comma or a semicolon last.
	longestBetween = 401
)

var (
	// nameThenValue finds an object or an item that gives a name, then its value under a key of its
	// own: the env of a container, the environment of a task of ECS or of Terraform, a variable of
	// Postman, a cookie of a browser or a HAR. Its name is matched first, then its value after
	// what comes between.
	nameThenValue = siblingPair{
		head:     regexp.MustCompile(`(?:^|[^A-Za-z0-9_])` + siblingNameKey + siblingName),
		tail:     regexp.MustCompile(`^` + siblingValueKey + siblingValue),
		keys:     []string{"value"},
		nameHead: true,
	}
	// valueThenName finds the same, its value first.
	valueThenName = siblingPair{
		head: regexp.MustCompile(`(?:^|[^A-Za-z0-9_])` + siblingValueKey + siblingValue),
		tail: regexp.MustCompile(`^` + siblingNameKey + siblingName),
		keys: []string{"name", "key"},
	}
	// nextItem is the start of the next item of a YAML list, which a name and a value never cross.
	nextItem = regexp.MustCompile(`\n[ \t]*-[ \t]`)
)

// siblingPair is a name and a value side by side: head finds the first of them, tail the other
// from its key, one of keys in lower case.
type siblingPair struct {
	head, tail *regexp.Regexp
	keys       []string
	nameHead   bool
}

// redactSiblings redacts the value an object or an item gives beside a name that says secret, the
// name first or last.
func redactSiblings(text string) string {
	return valueThenName.redact(nameThenValue.redact(text))
}

// redact redacts the values of the pairs of p in text. It searches again from the end of the
// name, or of the value, that comes first in a pair it leaves.
func (p siblingPair) redact(text string) string {
	lower := asciiLower(text)
	var b strings.Builder
	last := 0
	for pos := 0; pos < len(text); {
		h := p.head.FindStringSubmatchIndex(text[pos:])
		if h == nil {
			break
		}
		for i := range h {
			if h[i] >= 0 {
				h[i] += pos
			}
		}
		next := h[1]
		if p.nameHead {
			next = h[2*p.head.SubexpIndex("name")+1]
		}
		t := p.tailAfter(text, lower, h[1])
		if t == nil {
			pos = next
			continue
		}
		name, value := t, h
		nameRe, valueRe := p.tail, p.head
		if p.nameHead {
			name, value, nameRe, valueRe = h, t, p.head, p.tail
		}
		start, end := 0, 0
		for _, g := range []string{"vdouble", "vsingle", "vbare"} {
			if i := valueRe.SubexpIndex(g); value[2*i] >= 0 {
				start, end = value[2*i], value[2*i+1]
			}
		}
		n := nameRe.SubexpIndex("name")
		family, ok := siblingSecret(text[name[2*n]:name[2*n+1]], text[start:end])
		if !ok || nextItem.MatchString(text[h[1]:t[0]]) {
			pos = next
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

// tailAfter returns the match of the tail of p at the first of its keys that follows from past
// what may come between: longestBetween characters at most but brackets, a blank, a comma or a
// semicolon last, then the quote of the key. It finds the keys as literals in lower, text in lower
// case, so that a text costs its length whatever it holds.
func (p siblingPair) tailAfter(text, lower string, from int) []int {
	limit := min(len(text), from+longestBetween)
	if i := strings.IndexAny(text[from:limit], "{}[]"); i >= 0 {
		limit = from + i
	}
	// The key may start two characters past the between, after its quote, and the longest is five.
	window := lower[from:min(len(text), limit+2+len("value"))]
	for off := 0; ; {
		v := -1
		for _, k := range p.keys {
			if i := strings.Index(window[off:], k); i >= 0 && (v < 0 || off+i < v) {
				v = off + i
			}
		}
		if v < 0 {
			return nil
		}
		v += from
		for _, q := range []int{v - 2, v - 1, v} {
			if q-1 < from || q > limit || !keyQuoteOf(text[q:v]) || strings.IndexByte(" \t\n\r\f,;", text[q-1]) < 0 {
				continue
			}
			if t := p.tail.FindStringSubmatchIndex(text[q:]); t != nil {
				for i := range t {
					if t[i] >= 0 {
						t[i] += q
					}
				}
				return t
			}
		}
		off = v - from + 1
	}
}

// keyQuoteOf reports whether quote is what keyQuote matches: nothing, a quote, or a quote escaped.
func keyQuoteOf(quote string) bool {
	switch quote {
	case "", `"`, "'", `\"`, `\'`:
		return true
	}
	return false
}

// asciiLower returns text with its ASCII letters in lower case, its bytes where they were.
func asciiLower(text string) string {
	b := []byte(text)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// siblingSecret returns the family of the secret value holds beside name, or false when it holds
// none.
func siblingSecret(name, value string) (string, bool) {
	family, strong := secretName(name)
	if family == "" || !holdsSecret(value, name) || plainWords[strings.ToLower(value)] {
		return "", false
	}
	return family, strong || opaque(value)
}

var (
	// secretObject finds a key whose value is an object, in JSON or HCL, the object without another
	// in it.
	secretObject = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])` + siblingName + `[ \t]*[:=][ \t]*\{(?P<body>[^{}]*)\}`)
	// objectEntry is an entry of an object whose value is quoted.
	objectEntry = regexp.MustCompile(keyQuote + `(?P<key>[A-Za-z_][A-Za-z0-9_.-]*)` + keyQuote + `[ \t]*[:=][ \t]*` +
		`(?:\\?"(?P<vdouble>(?:[^"\\\n]|\\[^"\n])*)\\?"|'(?P<vsingle>[^'\n]*)')`)
	// secretHeader is a key of YAML whose value is below it: a mapping, or a scalar on the lines
	// that follow.
	secretHeader = regexp.MustCompile(`^( *(?:- +)?)["']?(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*:[ \t]*(?:#.*)?\r?$`)
	// headerEntry is an entry of YAML: its key, then its value, if any.
	headerEntry = regexp.MustCompile(`^( *(?:- +)?)["']?(?P<key>[A-Za-z_][A-Za-z0-9_.-]*)["']?:[ \t]*(?P<value>[^#\r\n]*?)[ \t]*(?:[ \t]#.*)?\r?$`)
)

// secretGroup returns the family of the secrets a key whose value holds several of them names: a
// name that says secret, or the plural of a password, a secret or a credential (secrets:).
func secretGroup(name string) string {
	if family, strong := secretName(name); strong {
		return family
	}
	for _, plural := range []string{"secrets", "passwords", "credentials"} {
		if words := nameWords(name); words[len(words)-1] == plural {
			family, _ := secretName(strings.TrimSuffix(name, "s"))
			return family
		}
	}
	return ""
}

// redactSecretObjects redacts every value under a key that says secret, but those whose key says
// something about the secret (its type, its name, its file): the outputs of Terraform
// ({"db_password": {"sensitive": true, "value": "x"}}), a group of secrets in JSON, HCL or YAML.
func redactSecretObjects(text string) string {
	if opensObject(text) {
		text = replaceGroups(secretObject, text, func(m []int) string {
			body := text[m[2*secretObject.SubexpIndex("body")]:m[2*secretObject.SubexpIndex("body")+1]]
			family := secretGroup(text[m[2*secretObject.SubexpIndex("name")]:m[2*secretObject.SubexpIndex("name")+1]])
			if family == "" {
				return ""
			}
			return redactEntries(body, family)
		}, secretObject.SubexpIndex("body"))
	}
	return redactSecretMappings(text)
}

// opensObject reports whether a brace of text opens the value of a key, after a colon or an equals
// sign and blanks, as secretObject needs: most texts hold none, and spare running it.
func opensObject(text string) bool {
	for from := 0; ; {
		i := strings.IndexByte(text[from:], '{')
		if i < 0 {
			return false
		}
		before := strings.TrimRight(text[:from+i], " \t")
		if strings.HasSuffix(before, ":") || strings.HasSuffix(before, "=") {
			return true
		}
		from += i + 1
	}
}

// redactEntries redacts the quoted values of the entries of body, but those whose key says
// something about the secret.
func redactEntries(body, family string) string {
	key := objectEntry.SubexpIndex("key")
	values := []int{objectEntry.SubexpIndex("vdouble"), objectEntry.SubexpIndex("vsingle")}
	var b strings.Builder
	last := 0
	for _, m := range objectEntry.FindAllStringSubmatchIndex(body, -1) {
		k := body[m[2*key]:m[2*key+1]]
		for _, g := range values {
			if m[2*g] < 0 {
				continue
			}
			value := body[m[2*g]:m[2*g+1]]
			if !entrySecret(k, value) {
				continue
			}
			b.WriteString(body[last:m[2*g]])
			b.WriteString(capture.Marker(family))
			last = m[2*g+1]
		}
	}
	b.WriteString(body[last:])
	return b.String()
}

// entrySecret reports whether value, under key in a group of secrets, is one.
func entrySecret(key, value string) bool {
	words := nameWords(key)
	return !aboutSecret[words[len(words)-1]] && holdsSecret(value, key) && !plainWords[strings.ToLower(value)]
}

// replaceGroups replaces, in each match of re in text, its group g by what replace gives for the
// match, or leaves it when replace gives nothing.
func replaceGroups(re *regexp.Regexp, text string, replace func(m []int) string, g int) string {
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		replaced := replace(m)
		if replaced == "" || replaced == text[m[2*g]:m[2*g+1]] {
			continue
		}
		b.WriteString(text[last:m[2*g]])
		b.WriteString(replaced)
		last = m[2*g+1]
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// redactSecretMappings redacts the values of the entries below a YAML key that says secret, at any
// depth, but those whose key says something about the secret, and the scalar such a key gives on
// the lines below it.
func redactSecretMappings(text string) string {
	lines := strings.SplitAfter(text, "\n")
	headerIndent, family := -1, ""
	changed := false
	for i, l := range lines {
		body := strings.TrimRight(l, "\r\n")
		content := strings.TrimLeft(body, " ")
		indent := len(body) - len(content)
		if content == "" || strings.HasPrefix(content, "#") {
			continue
		}
		if headerIndent >= 0 && indent <= headerIndent && !strings.HasPrefix(content, "- ") ||
			headerIndent >= 0 && indent < headerIndent {
			headerIndent = -1
		}
		if headerIndent < 0 {
			if m := secretHeader.FindStringSubmatch(body); m != nil {
				if family = secretGroup(m[2]); family != "" {
					headerIndent = len(m[1])
				}
			}
			continue
		}
		m := headerEntry.FindStringSubmatchIndex(body)
		if m == nil {
			// A scalar the key gives on the lines below it (password:\n  x), but an item of a list,
			// which names secrets (secrets:\n  - db_password).
			if strings.IndexByte("-[{", content[0]) < 0 && !strings.HasPrefix(content, "[redacted ") {
				lines[i] = body[:indent] + capture.Marker(family) + l[len(body):]
				changed = true
			}
			continue
		}
		key, value := body[m[4]:m[5]], body[m[6]:m[7]]
		if value == "" || strings.IndexByte("|>", value[0]) >= 0 || strings.HasPrefix(value, "[redacted") ||
			!entrySecret(key, strings.Trim(value, `"'`)) {
			continue
		}
		lines[i] = body[:m[6]] + capture.Marker(family) + body[m[7]:] + l[len(body):]
		changed = true
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "")
}

// cookieArray finds the array of the cookies of a browser or a HAR, without another array in it.
var cookieArray = regexp.MustCompile(keyQuote + `cookies` + keyQuote + `[ \t]*:[ \t]*\[(?P<body>[^\[\]]*)\]`)

// cookieValue finds the value of a cookie.
var cookieValue = regexp.MustCompile(keyQuote + `value` + keyQuote + `[ \t]*:[ \t]*\\?"((?:[^"\\\n]|\\[^"\n])*)\\?"`)

// redactCookieArrays redacts the value of every cookie of an array of cookies, whatever its name.
func redactCookieArrays(text string) string {
	body := cookieArray.SubexpIndex("body")
	return replaceGroups(cookieArray, text, func(m []int) string {
		return replaceGroups(cookieValue, text[m[2*body]:m[2*body+1]], func(v []int) string {
			if v[3] == v[2] {
				return ""
			}
			return capture.Marker("cookie")
		}, 1)
	}, body)
}

// blockIndicator is the indicator of a block scalar after the colon of its key, a tag or an anchor
// before it.
const blockIndicator = `:[ \t]*(?:(?:![^ \t\r\n]*|&[^ \t\r\n]+)[ \t]+)*[|>][-+0-9]*[ \t]*(?:#[^\r\n]*)?\r?$`

var (
	// blockHeader is a key of YAML whose value is a block scalar, on the lines below it (password: |,
	// password: !!str >-, password : |).
	blockHeader = regexp.MustCompile(`^( *(?:- +)?)["']?(?P<name>[A-Za-z_][A-Za-z0-9_.-]*)["']?[ \t]*` + blockIndicator)
	// anyBlock finds the indicator of a block scalar in a text.
	anyBlock = regexp.MustCompile(`(?m)` + blockIndicator)
)

// redactBlockScalars redacts each line of the block scalar of a YAML key that says secret, every
// line deeper than the key.
func redactBlockScalars(text string) string {
	if !anyBlock.MatchString(text) {
		return text
	}
	lines := strings.SplitAfter(text, "\n")
	inBlock, keyIndent, family := false, 0, ""
	changed := false
	for i, l := range lines {
		body := strings.TrimRight(l, "\r\n")
		content := strings.TrimLeft(body, " ")
		indent := len(body) - len(content)
		if inBlock {
			if content == "" {
				continue
			}
			if indent > keyIndent {
				if !strings.HasPrefix(content, "[redacted ") {
					lines[i] = body[:indent] + capture.Marker(family) + l[len(body):]
					changed = true
				}
				continue
			}
			inBlock = false
		}
		if m := blockHeader.FindStringSubmatch(body); m != nil {
			if f, strong := secretName(m[2]); strong {
				inBlock, keyIndent, family = true, len(m[1]), f
			}
		}
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "")
}
