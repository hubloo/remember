package patterns

import (
	"path"
	"regexp"
	"strings"
)

const (
	// arrayItem is an item of an array of strings, its content in a group.
	arrayItem = `(?:"((?:[^"\\\n]|\\.)*)"|'([^'\n]*)')`
	// flowItem is an item of a sequence of YAML in flow that no quote holds.
	flowItem = `[^\s,\[\]{}"'#]+`
)

var (
	// stringArray finds an array of strings of JSON, of YAML in flow or of code, on one line or one
	// item a line: the arguments of a command as exec, a container or a subprocess take them.
	stringArray = regexp.MustCompile(`\[\s*` + arrayItem + `(?:\s*,\s*` + arrayItem + `)+\s*,?\s*\]`)
	// arrayItems finds each item of an array of strings.
	arrayItems = regexp.MustCompile(arrayItem)
	// flowArray finds a sequence of YAML in flow whose items no quote holds, on one line or over
	// several (args: [--db-password, x]).
	flowArray = regexp.MustCompile(`\[\s*` + flowItem + `(?:\s*,\s*` + flowItem + `)+\s*,?\s*\]`)
	// flowItems finds each item of a sequence of flowArray.
	flowItems = regexp.MustCompile(flowItem)
	// listItem is an item of a list of YAML, on a line of its own, its content in a group.
	listItem = regexp.MustCompile(`^[ \t]*-[ \t]+(?:"((?:[^"\\\n]|\\.)*)"|'([^'\n]*)'|([^\s#"'][^#\n]*?))[ \t]*\r?$`)
)

// redactArgArrays redacts the passwords among the arguments of a command given as an array of
// strings, a sequence of YAML in flow or a list of YAML: the value after a flag that says secret
// (["--db-password", "x"], [--db-password, x], - --password), and after the flags of
// passwordCommands when the first item names one (["sshpass", "-p", "x"], ["mysql", "-px"]).
func redactArgArrays(text string) string {
	var secrets []secretSpan
	if quotedItems(text) {
		for _, m := range stringArray.FindAllStringIndex(text, -1) {
			var items [][2]int
			for _, i := range arrayItems.FindAllStringSubmatchIndex(text[m[0]:m[1]], -1) {
				g := 1
				if i[2] < 0 {
					g = 2
				}
				items = append(items, [2]int{m[0] + i[2*g], m[0] + i[2*g+1]})
			}
			secrets = append(secrets, argListPasswords(text, items)...)
		}
	}
	if flowFlags(text) {
		for _, m := range flowArray.FindAllStringIndex(text, -1) {
			var items [][2]int
			for _, i := range flowItems.FindAllStringIndex(text[m[0]:m[1]], -1) {
				items = append(items, [2]int{m[0] + i[0], m[0] + i[1]})
			}
			secrets = append(secrets, argListPasswords(text, items)...)
		}
	}
	if listFlags(text) {
		secrets = append(secrets, yamlListPasswords(text)...)
	}
	return replaceSpans(text, secrets)
}

// flowFlags reports whether text holds a bracket or a comma, then blanks and newlines, then a dash,
// as a sequence in flow of flags does.
func flowFlags(text string) bool {
	for i := range len(text) {
		if text[i] == '[' || text[i] == ',' {
			j := i + 1
			for j < len(text) && strings.IndexByte(" \t\r\n", text[j]) >= 0 {
				j++
			}
			if j < len(text) && text[j] == '-' {
				return true
			}
		}
	}
	return false
}

// listFlags reports whether text holds a dash, blanks, a quote or none, then a dash, as a list of
// YAML of flags does.
func listFlags(text string) bool {
	for i := range len(text) {
		if text[i] != '-' {
			continue
		}
		j := i + 1
		for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
			j++
		}
		if j == i+1 || j == len(text) {
			continue
		}
		if text[j] == '"' || text[j] == '\'' {
			j++
		}
		if j < len(text) && text[j] == '-' {
			return true
		}
	}
	return false
}

// quotedItems reports whether text holds a quote then a comma, blanks and newlines between, as
// the items of an array of strings do.
func quotedItems(text string) bool {
	for from := 0; ; {
		i := strings.IndexByte(text[from:], ',')
		if i < 0 {
			return false
		}
		j := from + i
		for j > 0 && strings.IndexByte(" \t\r\n", text[j-1]) >= 0 {
			j--
		}
		if j > 0 && (text[j-1] == '"' || text[j-1] == '\'') {
			return true
		}
		from += i + 1
	}
}

// yamlListPasswords returns where the passwords are among the lists of YAML of text, each run of
// lines that are items of one.
func yamlListPasswords(text string) []secretSpan {
	var secrets []secretSpan
	var items [][2]int
	flush := func() {
		if len(items) > 1 {
			secrets = append(secrets, argListPasswords(text, items)...)
		}
		items = items[:0]
	}
	for start := 0; start < len(text); {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += start
		}
		m := listItem.FindStringSubmatchIndex(text[start:end])
		if m == nil {
			flush()
		} else {
			for g := 1; g <= 3; g++ {
				if m[2*g] >= 0 {
					items = append(items, [2]int{start + m[2*g], start + m[2*g+1]})
				}
			}
		}
		start = end + 1
	}
	flush()
	return secrets
}

// argListPasswords returns where the secrets are among items, the arguments of a command: the
// value after a flag that says secret, unless it reads as the next flag, and the passwords of
// passwordCommands.
func argListPasswords(text string, items [][2]int) []secretSpan {
	var secrets []secretSpan
	for k, item := range items[:len(items)-1] {
		flag := text[item[0]:item[1]]
		if !strings.HasPrefix(flag, "-") || strings.Contains(flag, "=") {
			continue
		}
		if family, strong := secretName(strings.TrimLeft(flag, "-")); family != "" && strong {
			if value := text[items[k+1][0]:items[k+1][1]]; value != "" && !reference(value) && !flagLike(value) {
				secrets = append(secrets, secretSpan{items[k+1][0], items[k+1][1], family})
			}
		}
	}
	cmd := path.Base(text[items[0][0]:items[0][1]])
	spec, ok := passwordCommands[cmd]
	if !ok && strings.HasPrefix(cmd, "ldap") {
		spec, ok = ldapW, true
	}
	if ok {
		for _, p := range argPasswords(text, items[1:], spec) {
			secrets = append(secrets, secretSpan{p[0], p[1], "password"})
		}
	}
	return secrets
}
