package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// sqlPassword is where SQL gives a user or a role its password: WITH PASSWORD, ENCRYPTED
// PASSWORD, PASSWORD = of SQL Server, SET PASSWORD FOR u =, the PASSWORD() of MySQL, IDENTIFIED BY,
// IDENTIFIED WITH plugin BY, the plugin quoted or not, over the lines of a statement. The password
// follows.
var sqlPassword = regexp.MustCompile(`(?i)^(?:password(?:\s*\(\s*|\s*=\s*|\s+for\s+[^\s=]+\s*=\s*|\s+)|` +
	`(?P<identified>identified(?:\s+with\s+(?:[A-Za-z0-9_]+|'[A-Za-z0-9_]+'|"[A-Za-z0-9_]+"|` + "`[A-Za-z0-9_]+`" +
	`))?\s+by\s+))`)

var sqlIdentifiedGroup = sqlPassword.SubexpIndex("identified")

// redactSQLPasswords redacts the passwords SQL gives users and roles: quoted, or bare for Oracle
// (IDENTIFIED BY x). A parameter or a variable in their place stays, but in a quote never closed,
// which runs to the end of its line.
func redactSQLPasswords(text string) string {
	var b strings.Builder
	last, next := 0, 0
	for _, p := range sqlKeywords(text) {
		if p < next {
			continue
		}
		m := sqlPassword.FindStringSubmatchIndex(text[p:])
		if m == nil {
			continue
		}
		start, end, closed := sqlValue(text, p+m[1], m[2*sqlIdentifiedGroup] >= 0)
		// A keyword inside the password is part of it.
		next = max(p+m[1], end)
		if start < last || start == end {
			continue
		}
		value := text[start:end]
		if closed && (!holdsSecret(value, "password") || strings.EqualFold(value, "password") || reference(value)) {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(capture.Marker("password"))
		last = end
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

// sqlKeywords returns, in order, where a word of text starts with password or identified, in any
// case: sqlPassword runs from there alone, not from every byte of a long text.
func sqlKeywords(text string) []int {
	var starts []int
	for i := range len(text) {
		if i > 0 && (isLetter(text[i-1]) || '0' <= text[i-1] && text[i-1] <= '9' || text[i-1] == '_') {
			continue
		}
		for _, word := range []string{"password", "identified"} {
			if toLower(text[i]) == word[0] && len(text)-i >= len(word) && strings.EqualFold(text[i:i+len(word)], word) {
				starts = append(starts, i)
			}
		}
	}
	return starts
}

// sqlValue returns where the password that starts at pos is, inside its quotes, and whether its
// quote closes, on its line. A bare password is one only where bare is.
func sqlValue(text string, pos int, bare bool) (start, end int, closed bool) {
	if pos >= len(text) {
		return pos, pos, true
	}
	if start, end, _, closed, ok := sqlString(text, pos, false); ok {
		return start, end, closed
	}
	if !bare {
		return pos, pos, true
	}
	end = pos
	for end < len(text) && strings.IndexByte(" \t\r\n;'\"(),", text[end]) < 0 {
		end++
	}
	return pos, end, true
}

// sqlString reads the string of SQL that starts at pos, its prefix included. A string of escapes
// (E'…') takes backslash escapes; a plain string, national (N'…') or of Unicode (U&'…') takes
// doubled quotes, and backslash escapes too when its quote closes before more of the string or
// never closes otherwise (the strings of MySQL); a string between dollars ($$…$$, $tag$…$tag$)
// takes anything. It returns where its content is, where the string ends past its closing quote,
// and whether that quote closes it on its line, or before the end of text when lines is set; ok
// is false when no string starts at pos.
func sqlString(text string, pos int, lines bool) (start, end, after int, closed, ok bool) {
	if tag := dollarTag.FindString(text[pos:]); tag != "" {
		start = pos + len(tag)
		for i := start; i < len(text); i++ {
			switch {
			case !lines && (text[i] == '\n' || text[i] == '\r'):
				return start, i, i, false, true
			case text[i] == '$' && strings.HasPrefix(text[i:], tag):
				return start, i, i + len(tag), true, true
			}
		}
		return start, len(text), len(text), false, true
	}
	escapes := false
	switch rest := strings.ToUpper(text[pos:min(pos+3, len(text))]); {
	case strings.HasPrefix(rest, "E'"):
		pos, escapes = pos+1, true
	case strings.HasPrefix(rest, "N'"):
		pos++
	case strings.HasPrefix(rest, "U&'"):
		pos += 2
	}
	q := text[pos]
	if q != '\'' && q != '"' {
		return 0, 0, 0, false, false
	}
	end, closed = sqlQuoted(text, pos+1, q, escapes, lines)
	if !escapes && (!closed || text[end-1] == '\\' && end+1 < len(text) && strings.IndexByte(" \t\r\n;,)", text[end+1]) < 0) {
		if e, c := sqlQuoted(text, pos+1, q, true, lines); c || closed {
			end, closed = e, c
		}
	}
	after = end
	if closed {
		after++
	}
	return pos + 1, end, after, closed, true
}

// sqlStringAt reads the string that starts at i, as sqlString over lines, where one can start: at
// a quote, at a dollar, or at the prefix of a string that starts a word.
func sqlStringAt(text string, i int) (start, end, after int, closed, ok bool) {
	switch text[i] {
	case '\'', '"', '$':
	case 'E', 'e', 'N', 'n', 'U', 'u':
		if i > 0 && isWordByte(text[i-1]) {
			return 0, 0, 0, false, false
		}
	default:
		return 0, 0, 0, false, false
	}
	return sqlString(text, i, true)
}

// dollarTag is the tag that opens a string between dollars of PostgreSQL, and closes it.
var dollarTag = regexp.MustCompile(`^\$(?:[A-Za-z_][A-Za-z0-9_]*)?\$`)

// lineEnd returns where the line of pos ends, before its newline.
func lineEnd(text string, pos int) int {
	if i := strings.IndexAny(text[pos:], "\r\n"); i >= 0 {
		return pos + i
	}
	return len(text)
}

// sqlQuoted returns where the string whose content starts at start ends, at its closing quote q,
// and whether one closes it before the end of its line, or of text when lines is set.
func sqlQuoted(text string, start int, q byte, escapes, lines bool) (int, bool) {
	for i := start; i < len(text); i++ {
		switch c := text[i]; {
		case !lines && (c == '\n' || c == '\r'):
			return i, false
		case escapes && c == '\\':
			i++
		case c == q && i+1 < len(text) && text[i+1] == q:
			i++
		case c == q:
			return i, true
		}
	}
	return len(text), false
}

// sqlInsert finds an insert of SQL that names its columns, up to its first row of values: INSERT,
// its modifiers (IGNORE, LOW_PRIORITY, OR REPLACE), REPLACE, INTO or none, VALUES or VALUE.
var sqlInsert = regexp.MustCompile(`(?i)\b(?:insert|replace)\s+(?:(?:ignore|low_priority|delayed|high_priority|or\s+\w+)\s+)*` +
	`(?:into\s+)?[^\s(]+\s*\((?P<columns>[^()]*)\)\s*values?\s*\(`)

var sqlColumnsGroup = sqlInsert.SubexpIndex("columns")

// redactSQLInserts redacts the strings an insert gives the columns whose name says secret, in each
// of its rows (INSERT INTO users (email, password) VALUES ('a', 'x'), ('b', 'y')). The rows of an
// insert are read up to the next insert at most. A row that can't be read is redacted from the
// first value it can't read, when a secret column has its value there or later, to the end of its
// line.
func redactSQLInserts(text string) string {
	var secrets []secretSpan
	inserts := sqlInsert.FindAllStringSubmatchIndex(text, -1)
	for k, m := range inserts {
		limit := len(text)
		if k+1 < len(inserts) {
			limit = inserts[k+1][0]
		}
		columns := strings.Split(text[m[2*sqlColumnsGroup]:m[2*sqlColumnsGroup+1]], ",")
		for i, c := range columns {
			columns[i] = strings.Trim(c, " \t\r\n\"'`[]")
		}
		for pos := m[1]; ; {
			values, end, ok := sqlRow(text[:limit], pos)
			for i, v := range values[:min(len(values), len(columns))] {
				if s, ok := sqlColumnSecret(text[:limit], v, columns[i]); ok {
					secrets = append(secrets, s)
				}
			}
			if !ok {
				if s, ok := sqlRowRest(text[:limit], pos, values, columns); ok {
					secrets = append(secrets, s)
				}
				break
			}
			next := strings.TrimLeft(text[end:limit], " \t\r\n")
			if !strings.HasPrefix(next, ",") {
				break
			}
			next = strings.TrimLeft(next[1:], " \t\r\n")
			if !strings.HasPrefix(next, "(") {
				break
			}
			pos = limit - len(next) + 1
		}
	}
	return replaceSpans(text, secrets)
}

// sqlRow returns where the values of the row whose first starts at pos are, up to the parenthesis
// that closes it, and where the row ends past that parenthesis. A value holds strings, over lines
// too, and runs to the next comma outside its parentheses. When a string never closes, or no
// parenthesis closes the row, it returns the values it read whole, and false.
func sqlRow(text string, pos int) (values [][2]int, end int, ok bool) {
	depth, start := 0, pos
	for i := pos; i < len(text); i++ {
		if _, _, after, closed, ok := sqlStringAt(text, i); ok {
			if !closed {
				return values, 0, false
			}
			i = after - 1
			continue
		}
		switch c := text[i]; c {
		case '(':
			depth++
		case ')', ',':
			if depth > 0 {
				if c == ')' {
					depth--
				}
				continue
			}
			values = append(values, [2]int{start, i})
			if c == ')' {
				return values, i + 1, true
			}
			start = i + 1
		}
	}
	return values, 0, false
}

// sqlColumnSecret returns where the value v of a column is a secret, inside the quotes of its first
// string, whatever follows that string (a cast, a collation) or comes before it (a call), when the
// name of the column says it holds one.
func sqlColumnSecret(text string, v [2]int, column string) (secretSpan, bool) {
	if family, _ := secretName(column); family == "" {
		return secretSpan{}, false
	}
	for i := v[0]; i < v[1]; i++ {
		start, end, after, closed, ok := sqlStringAt(text, i)
		if !ok {
			continue
		}
		content := text[start:end]
		family, ok := siblingSecret(column, content)
		if !closed || after > v[1] || !ok || reference(content) {
			return secretSpan{}, false
		}
		return secretSpan{start, end, family}, true
	}
	return secretSpan{}, false
}

// sqlRowRest returns, for a row that can't be read, where its first value not read whole starts,
// inside the quotes of its string, to the end of that line, when a secret column has its value
// there or later.
func sqlRowRest(text string, pos int, values [][2]int, columns []string) (secretSpan, bool) {
	for i := len(values); i < len(columns); i++ {
		family, _ := secretName(columns[i])
		if family == "" {
			continue
		}
		from := pos
		if len(values) > 0 {
			from = values[len(values)-1][1] + 1
		}
		from = len(text) - len(strings.TrimLeft(text[from:], " \t\r\n"))
		if from == len(text) {
			return secretSpan{}, false
		}
		if start, _, _, _, ok := sqlStringAt(text, from); ok {
			from = start
		}
		end := lineEnd(text, from)
		return secretSpan{from, end, family}, from < end
	}
	return secretSpan{}, false
}
