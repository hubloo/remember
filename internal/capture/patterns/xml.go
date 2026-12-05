package patterns

import (
	"regexp"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

var (
	// xmlOpen finds the opening tag of an element of XML: its tag and its attributes.
	xmlOpen = regexp.MustCompile(`<(?P<tag>[A-Za-z_][A-Za-z0-9_.:-]*)(?P<attrs>\s[^<>]*)?>`)
	// xmlName is the name or the key attribute of an element, which names its content
	// (<string name="api_key">, <entry key="api_token">).
	xmlName = regexp.MustCompile(`\b(?:name|key)[ \t]*=[ \t]*["']([^"'<>]*)["']`)
	// plistKey finds a key of a property list then the opening tag of its string or its data.
	plistKey = regexp.MustCompile(`<key>(?P<key>[^<>]*)</key>\s*<(?P<type>string|data)>`)
)

var (
	xmlTagGroup   = xmlOpen.SubexpIndex("tag")
	xmlAttrsGroup = xmlOpen.SubexpIndex("attrs")
	plistKeyGroup = plistKey.SubexpIndex("key")
	plistType     = plistKey.SubexpIndex("type")
)

const (
	cdataOpen  = "<![CDATA["
	cdataClose = "]]>"
)

// redactXML redacts the content of an element of XML that a name says is a secret: its tag
// (<password>), its name or key attribute (<string name="api_key">), or the key of a property list
// before it (<key>APIToken</key><string>). Each tag and each section of CDATA is read once, so a
// text costs its length whatever it holds.
func redactXML(text string) string {
	sections := cdataSections(text)
	var secrets []secretSpan
	for _, m := range xmlOpen.FindAllStringSubmatchIndex(text, -1) {
		tag := text[m[2*xmlTagGroup]:m[2*xmlTagGroup+1]]
		names := []string{tag[strings.LastIndexByte(tag, ':')+1:]}
		if m[2*xmlAttrsGroup] >= 0 {
			for _, n := range xmlName.FindAllStringSubmatch(text[m[2*xmlAttrsGroup]:m[2*xmlAttrsGroup+1]], -1) {
				names = append(names, n[1])
			}
		}
		if s, ok := elementSecret(text, m[1], tag, names, sections); ok {
			secrets = append(secrets, s)
		}
	}
	for _, m := range plistKey.FindAllStringSubmatchIndex(text, -1) {
		key := text[m[2*plistKeyGroup]:m[2*plistKeyGroup+1]]
		if s, ok := elementSecret(text, m[1], text[m[2*plistType]:m[2*plistType+1]], []string{key}, sections); ok {
			secrets = append(secrets, s)
		}
	}
	return replaceSpans(text, secrets)
}

// secretSpan is where a secret is in a text, and its family.
type secretSpan struct {
	start, end int
	family     string
}

// replaceSpans replaces each secret of spans in text by the marker of its family, in the order of
// their starts, but a secret that starts inside the one before.
func replaceSpans(text string, spans []secretSpan) string {
	if spans == nil {
		return text
	}
	slices.SortFunc(spans, func(a, b secretSpan) int { return a.start - b.start })
	var b strings.Builder
	last := 0
	for _, s := range spans {
		if s.start < last {
			continue
		}
		b.WriteString(text[last:s.start])
		b.WriteString(capture.Marker(s.family))
		last = s.end
	}
	b.WriteString(text[last:])
	return b.String()
}

// cdataSections returns the sections of CDATA of text, from the start of each to where its end
// starts: a section runs to the first end after it, whatever it holds, another opening included.
// A section never closed is none.
func cdataSections(text string) map[int]int {
	sections := map[int]int{}
	for from := 0; ; {
		i := strings.Index(text[from:], cdataOpen)
		if i < 0 {
			return sections
		}
		start := from + i
		end := strings.Index(text[start+len(cdataOpen):], cdataClose)
		if end < 0 {
			return sections
		}
		sections[start] = start + len(cdataOpen) + end
		from = sections[start] + len(cdataClose)
	}
}

// elementSecret returns where the content of the element whose opening tag ends at pos is, past
// its blanks, and the family of its secret when one of names says it is one. Its content is a
// section of CDATA, or text up to the next tag; the closing tag of tag follows it.
func elementSecret(text string, pos int, tag string, names []string, sections map[int]int) (secretSpan, bool) {
	if !slices.ContainsFunc(names, func(name string) bool { family, _ := secretName(name); return family != "" }) {
		return secretSpan{}, false
	}
	start, end, after := pos, 0, 0
	if strings.HasPrefix(text[pos:], cdataOpen) {
		closing, ok := sections[pos]
		if !ok {
			return secretSpan{}, false
		}
		start, end, after = pos+len(cdataOpen), closing, closing+len(cdataClose)
	} else {
		next := strings.IndexByte(text[pos:], '<')
		if next < 0 {
			return secretSpan{}, false
		}
		end, after = pos+next, pos+next
	}
	if !closes(text[after:], tag) {
		return secretSpan{}, false
	}
	value := strings.TrimSpace(text[start:end])
	start += strings.Index(text[start:end], value)
	end = start + len(value)
	for _, name := range names {
		if family, ok := siblingSecret(name, value); ok {
			return secretSpan{start, end, family}, true
		}
	}
	return secretSpan{}, false
}

// closes reports whether text starts with the closing tag of tag, blanks allowed before its end
// (</password >).
func closes(text, tag string) bool {
	rest, ok := strings.CutPrefix(text, "</"+tag)
	return ok && strings.HasPrefix(strings.TrimLeft(rest, " \t\r\n"), ">")
}
