package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

var (
	// cookieHeader finds a Cookie or a Set-Cookie header and what separates it from its cookies.
	cookieHeader = regexp.MustCompile("(?i)\\b(?:set-)?cookie(?:\\\\?[\"'`]\\]?[ \\t]*[:=,]|[ \\t]*[:=])[ \\t]*" + quote)
	// curlCookie finds the cookies curl sends with -b or --cookie.
	curlCookie = regexp.MustCompile("(?:^|\\s)(?:-b|--cookie)(?:[ \\t]+|=)" + quote)
	// cookiesFile finds the value of a cookie in a line of a cookies file of Netscape, which curl
	// and the browsers write: its domain, its flag, its path, its secure flag, its expiry, its name
	// and its value, separated by tabs.
	cookiesFile = regexp.MustCompile(`(?m)^[^\t\n]+\t(?:TRUE|FALSE)\t[^\t\n]*\t(?:TRUE|FALSE)\t[0-9]+\t[^\t\n]*\t([^\t\r\n]+)`)
)

// cookieAttributes are the attributes of a Set-Cookie header, which hold no secret.
var cookieAttributes = map[string]bool{
	"path": true, "domain": true, "expires": true, "httponly": true, "samesite": true, "secure": true,
	"max-age": true, "priority": true, "partitioned": true,
}

// redactCookies redacts the value of each cookie a Cookie or a Set-Cookie header, or curl, sends:
// a cookie authenticates whoever holds it as the session it names.
func redactCookies(text string) string {
	text = redactCookieLists(text, cookieHeader, false)
	return redactCookieLists(text, curlCookie, true)
}

// redactCookieLists redacts the values of the cookies after each match of re: to the end of its
// line, or of its string, or to the first blank when blankEnds and no quote opened them.
func redactCookieLists(text string, re *regexp.Regexp, blankEnds bool) string {
	matches := re.FindAllStringIndex(text, -1)
	if matches == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if m[0] < last {
			continue
		}
		quoted := m[1] > 0 && strings.IndexByte("\"'`", text[m[1]-1]) >= 0
		end := cookiesEnd(text, m[1], blankEnds && !quoted)
		b.WriteString(text[last:m[1]])
		b.WriteString(redactCookieList(text[m[1]:end]))
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}

// cookiesEnd returns where the cookies that start at start end: at the end of their line or of
// their string, or at the first blank when blankEnds.
func cookiesEnd(text string, start int, blankEnds bool) int {
	for i := start; i < len(text); i++ {
		c := text[i]
		if c == '\n' || c == '\r' || strings.IndexByte("\"'`", c) >= 0 || blankEnds && (c == ' ' || c == '\t') ||
			c == '\\' && i+1 < len(text) && strings.IndexByte("nr\"", text[i+1]) >= 0 {
			return i
		}
	}
	return len(text)
}

// redactCookieList redacts the value of each cookie of list, name=value pairs separated by
// semicolons, but for the attributes of a Set-Cookie header and a reference.
func redactCookieList(list string) string {
	pairs := strings.Split(list, ";")
	for i, pair := range pairs {
		name, value, found := strings.Cut(pair, "=")
		value = strings.TrimSpace(value)
		if !found || cookieAttributes[strings.ToLower(strings.TrimSpace(name))] || value == "" ||
			reference(value) || strings.HasPrefix(value, "[redacted") {
			continue
		}
		pairs[i] = name + "=" + capture.Marker("cookie")
	}
	return strings.Join(pairs, ";")
}
