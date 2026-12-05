package patterns

import (
	"regexp"
	"strings"
)

// flagPattern finds a long flag of a command line, of two dashes or of one as Go parses them
// (-password x), given its value after a blank (--password x), and a setting of aws configure set
// (aws configure set aws_session_token x). The value is quoted, or runs to the first blank,
// whatever symbols it holds; one that starts with a dash is the next flag.
var flagPattern = regexp.MustCompile("(?:^|[\\s\"'`(])(?:--?(?P<flag>[A-Za-z][A-Za-z0-9_-]*)|" +
	`aws[ \t]+configure[ \t]+set[ \t]+(?:[A-Za-z0-9_-]+\.)*(?P<setting>[A-Za-z0-9_]+))[ \t]+` +
	`(?:\\"(?P<escaped>(?:[^"\\\r\n]|\\[^"])*)\\"|"(?P<double>[^"\r\n]*)"|'(?P<single>[^'\r\n]*)'|` +
	"(?P<bare>(?:[^\\s\"'`\\\\<\\[{-]|\\\\[^\\s\"'`nrt])(?:[^\\s\"'`\\\\]|\\\\[^\\s\"'`nrt])*))")

var (
	flagGroup      = flagPattern.SubexpIndex("flag")
	settingGroup   = flagPattern.SubexpIndex("setting")
	flagBareGroup  = flagPattern.SubexpIndex("bare")
	flagValueGroup = []int{
		flagPattern.SubexpIndex("escaped"),
		flagPattern.SubexpIndex("double"),
		flagPattern.SubexpIndex("single"),
		flagBareGroup,
	}
)

// redactFlags redacts the value of a flag or a setting whose name says secret, as the assignments
// are: --token x as --token=x.
var redactFlags = rule{re: flagPattern, secret: flagged}.redact

// flagged returns where the value of the flag m is in text and the family of the secret it holds,
// or false when its name says no secret or its value is none. A short word of lower case letters is
// the prose of a help rather than a secret: pass --token or --password.
func flagged(text string, m []int) (start, end int, family string, ok bool) {
	name := ""
	for _, g := range []int{flagGroup, settingGroup} {
		if m[2*g] >= 0 {
			name = text[m[2*g]:m[2*g+1]]
		}
	}
	family, strong := secretName(name)
	if family == "" {
		return 0, 0, "", false
	}
	for _, g := range flagValueGroup {
		if m[2*g] >= 0 {
			start, end = m[2*g], m[2*g+1]
		}
	}
	value := text[start:end]
	if !holdsSecret(value, name) || plainWords[strings.ToLower(value)] || proseWord(value) {
		return 0, 0, "", false
	}
	return start, end, family, strong || opaque(value)
}

// proseWord reports whether value is a word of at most four lower case letters.
func proseWord(value string) bool {
	return len(value) <= 4 && strings.IndexFunc(value, func(c rune) bool { return c < 'a' || c > 'z' }) < 0
}

// redactCurlUser redacts the password curl sends with -u or --user, user:password, in a command
// that may go on over several lines, past quoted arguments whatever they hold (a URL with a
// query); an unquoted &&, | or ; ends the command. A variable in its place stays.
var redactCurlUser = format("password", `\bcurl\b(?:[^\n|;&\\"']|\\[\s\S]|"[^"\n]*"|'[^'\n]*'|&[^&\n])*?[ \t]`+
	`(?:-u[ \t]*|--user[ \t=]+)(?:\\?["'])?[^\s:"'\\]*:([^\s"'\\\[][^\s"'\\]*)`, 1,
	func(subs []string) bool { return !reference(subs[1]) })

// commandArgs are the arguments of a command up to a flag, on its line, before a pipe or another
// command.
const commandArgs = `(?:[^\n|;&]*?[ \t])?`

// shortPassword finds the password a command takes after a flag of one letter: glued to -p for
// mysql and its tools, after -p for sshpass and the login of docker and its kin, after -a for
// redis-cli and httpie (user:password). It is quoted, or runs to the first blank; -p alone, which
// asks mysql for the password, gives none.
var shortPassword = regexp.MustCompile("(?:^|[\\s;&|(`\"'])(?:" +
	`(?:mysql|mysqldump|mysqladmin|mariadb|mariadb-dump)[ \t]` + commandArgs + `-p|` +
	`sshpass[ \t]` + commandArgs + `-p[ \t]*|` +
	`(?:docker|podman|nerdctl|buildah|skopeo|helm)[ \t]` + commandArgs + `login[ \t]` + commandArgs + `-p[ \t]+|` +
	`(?:redis-cli|https?|xhs?)[ \t]` + commandArgs + `-a[ \t]+)` +
	`(?:"(?P<double>[^"\n]*)"|'(?P<single>[^'\n]*)'|(?P<bare>[^\s"'` + "`" + `]+))`)

// shortValueGroups are the groups of the password of shortPassword.
var shortValueGroups = []int{
	shortPassword.SubexpIndex("double"),
	shortPassword.SubexpIndex("single"),
	shortPassword.SubexpIndex("bare"),
}

// redactShortPasswords redacts the passwords commands take after a flag of one letter; a variable
// in their place stays.
var redactShortPasswords = rule{re: shortPassword, secret: func(text string, m []int) (int, int, string, bool) {
	for _, g := range shortValueGroups {
		if m[2*g] >= 0 {
			value := text[m[2*g]:m[2*g+1]]
			return m[2*g], m[2*g+1], "password", value != "" && !reference(value)
		}
	}
	return 0, 0, "", false
}}.redact
