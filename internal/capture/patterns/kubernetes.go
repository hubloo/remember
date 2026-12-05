package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

var (
	// kubernetesSecret finds the kind of a Secret of Kubernetes: in YAML, quoted or not, in a list,
	// before a comment; in JSON, inside a JSON string or not.
	kubernetesSecret = regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]+)?["']?kind["']?:[ \t]*["']?Secret["']?[ \t]*(?:#.*)?\r?$|` +
		`\\?"kind\\?"[ \t]*:[ \t]*\\?"Secret\\?"`)
	// secretDataJSON starts the data of a Secret in JSON, its quote in its group: a quote, or a
	// quote escaped in a JSON string.
	secretDataJSON = regexp.MustCompile(`(\\?")(?:data|stringData)\\?"[ \t]*:[ \t]*\{`)
	// secretDataYAML starts the data of a Secret in YAML, at its indent, as a key of its own or of
	// an item of a list, with its entries below it, or in a flow mapping.
	secretDataYAML = regexp.MustCompile(`^( *(?:- +)?)["']?(?:data|stringData)["']?:[ \t]*(\{.*\})?[ \t]*(?:#.*)?\r?$`)
	// secretEntry is an entry of the data of a Secret in YAML: its key, quoted or not, then its
	// value.
	secretEntry = regexp.MustCompile(`^( +(?:"[^"]*"|'[^']*'|[^:\s]+)[ \t]*:[ \t]*)(\S.*?)\r?$`)
	// flowEntry is an entry of a flow mapping: its key, then its value.
	flowEntry = regexp.MustCompile(`((?:"[^"]*"|'[^']*'|[^,{}:\s]+)[ \t]*:[ \t]*)([^,{}]+?)([ \t]*[,}])`)
)

// redactKubernetesSecrets redacts every value of the data of a Secret of Kubernetes, whatever its
// key: a Secret holds nothing else in its data, and its keys name files and settings as often as
// secrets. It runs on a text that holds the kind of a Secret, and takes every data of it, in JSON
// (one Secret, the items of a list, inside a JSON string) and in YAML (one Secret or several,
// entries below the data or in a flow mapping).
func redactKubernetesSecrets(text string) string {
	if !kubernetesSecret.MatchString(text) {
		return text
	}
	return redactSecretDataYAML(redactSecretDataJSON(text))
}

// redactSecretDataJSON replaces every string of each data object of text but its keys, through
// the strings, the escapes and the objects it holds, to the brace that closes it.
func redactSecretDataJSON(text string) string {
	var b strings.Builder
	last := 0
	for _, m := range secretDataJSON.FindAllStringSubmatchIndex(text, -1) {
		if m[0] < last {
			continue
		}
		s := jsonScanner{text: text, escaped: m[3]-m[2] == 2}
		b.WriteString(text[last:m[1]])
		last = s.redactObject(&b, m[1])
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// jsonScanner reads JSON in text, or JSON inside a JSON string when escaped: each of its
// characters then takes an escape of the string, two bytes, or one byte.
type jsonScanner struct {
	text    string
	escaped bool
}

// next returns the character of the JSON at i, and where the one after it starts.
func (s jsonScanner) next(i int) (byte, int) {
	if s.escaped && s.text[i] == '\\' && i+1 < len(s.text) {
		return s.text[i+1], i + 2
	}
	return s.text[i], i + 1
}

// redactObject writes the object whose content starts at start, after its opening brace, with
// every string but its keys replaced, and returns where it ends, after its closing brace, or at
// the end of text.
func (s jsonScanner) redactObject(b *strings.Builder, start int) int {
	depth := 1
	i := start
	for i < len(s.text) && depth > 0 {
		c, after := s.next(i)
		switch c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case '"':
			end := s.stringEnd(after)
			if s.isKey(end) {
				b.WriteString(s.text[i:end])
			} else {
				b.WriteString(s.text[i:after])
				b.WriteString(capture.Marker("secret"))
				b.WriteString(s.text[s.closingQuote(end):end])
			}
			i = end
			continue
		}
		b.WriteString(s.text[i:after])
		i = after
	}
	return i
}

// stringEnd returns where the string whose content starts at start ends, after its closing quote,
// or the end of text.
func (s jsonScanner) stringEnd(start int) int {
	for i := start; i < len(s.text); {
		c, after := s.next(i)
		switch c {
		case '\\':
			if after < len(s.text) {
				_, after = s.next(after)
			}
		case '"':
			return after
		}
		i = after
	}
	return len(s.text)
}

// closingQuote returns where the closing quote of the string that ends at end starts.
func (s jsonScanner) closingQuote(end int) int {
	if s.escaped && end >= 2 && s.text[end-2] == '\\' {
		return end - 2
	}
	if end > 0 && s.text[end-1] == '"' {
		return end - 1
	}
	return end
}

// isKey reports whether the string that ends at end is a key: a colon follows it.
func (s jsonScanner) isKey(end int) bool {
	for i := end; i < len(s.text); {
		c, after := s.next(i)
		switch c {
		case ' ', '\t', '\r', '\n':
			i = after
			continue
		}
		return c == ':'
	}
	return false
}

// redactSecretDataYAML replaces the value of each entry of each data of text in YAML, and every
// line of a block value of one.
func redactSecretDataYAML(text string) string {
	lines := strings.SplitAfter(text, "\n")
	dataIndent, blockIndent := -1, -1
	for i, l := range lines {
		body := strings.TrimRight(l, "\r\n")
		content := strings.TrimLeft(body, " ")
		indent := len(body) - len(content)
		if content != "" && dataIndent >= 0 && indent <= dataIndent && !strings.HasPrefix(content, "#") {
			dataIndent, blockIndent = -1, -1
		}
		if content != "" && blockIndent >= 0 && indent <= blockIndent {
			blockIndent = -1
		}
		switch {
		case dataIndent < 0:
			m := secretDataYAML.FindStringSubmatchIndex(body)
			if m == nil {
				continue
			}
			if m[4] >= 0 {
				lines[i] = body[:m[4]] + flowEntry.ReplaceAllString(body[m[4]:m[5]], "${1}"+capture.Marker("secret")+"${3}") +
					body[m[5]:] + l[len(body):]
				continue
			}
			dataIndent = m[3] - m[2]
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
