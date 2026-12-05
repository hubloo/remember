package patterns

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

// flagPattern finds a long flag of a command line, of two dashes or of one as Go parses them
// (-password x), given its value after a blank (--password x), and a setting of aws configure set
// (aws configure set aws_session_token x). The value is quoted, or runs to the first blank,
// whatever symbols it holds; one that starts with a dash is the next flag, but when more than lower
// case letters follow the dash (--password -Xy9z).
var flagPattern = regexp.MustCompile("(?:^|[\\s\"'`(])(?:--?(?P<flag>[A-Za-z][A-Za-z0-9_-]*)|" +
	`aws[ \t]+configure[ \t]+set[ \t]+(?:[A-Za-z0-9_-]+\.)*(?P<setting>[A-Za-z0-9_]+))[ \t]+` +
	`(?:\\"(?P<escaped>(?:[^"\\\r\n]|\\[^"])*)\\"|"(?P<double>[^"\r\n]*)"|'(?P<single>[^'\r\n]*)'|` +
	"(?P<bare>(?:[^\\s\"'`\\\\<\\[{-]|\\\\[^\\s\"'`nrt])(?:[^\\s\"'`\\\\]|\\\\[^\\s\"'`nrt])*)|" +
	"(?P<dash>-[^\\s\"'`\\\\]*[^\\sa-z\"'`\\\\-][^\\s\"'`\\\\]*))")

var (
	flagGroup      = flagPattern.SubexpIndex("flag")
	settingGroup   = flagPattern.SubexpIndex("setting")
	flagBareGroup  = flagPattern.SubexpIndex("bare")
	flagValueGroup = []int{
		flagPattern.SubexpIndex("escaped"),
		flagPattern.SubexpIndex("double"),
		flagPattern.SubexpIndex("single"),
		flagBareGroup,
		flagPattern.SubexpIndex("dash"),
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
	if !holdsSecret(value, name) || plainWords[strings.ToLower(value)] || proseWord(value) || flagLike(value) {
		return 0, 0, "", false
	}
	return start, end, family, strong || opaque(value)
}

// proseWord reports whether value is a word of at most four lower case letters.
func proseWord(value string) bool {
	return len(value) <= 4 && strings.IndexFunc(value, func(c rune) bool { return c < 'a' || c > 'z' }) < 0
}

// redactCurlUser redacts the password curl sends with -u or --user, user:password, and to a proxy
// with -U or --proxy-user, in a command
// that may go on over several lines, past quoted arguments whatever they hold (a URL with a
// query); an unquoted &&, | or ; ends the command. A variable in its place stays.
var redactCurlUser = format("password", `\bcurl\b(?:[^\n|;&\\"']|\\[\s\S]|"[^"\n]*"|'[^'\n]*'|&[^&\n])*?[ \t]`+
	`(?:-[uU][ \t]*|--(?:proxy-)?user[ \t=]+)(?:\\?["'])?[^\s:"'\\]*:([^\s"'\\\[][^\s"'\\]*)`, 1,
	func(subs []string) bool { return !reference(subs[1]) })

// passwordFlag is a flag that takes a password: glued to it (mysql -pX), after a blank (sshpass
// -p X), or either; after says what the password follows inside the value (the % of the user of
// smbclient).
type passwordFlag struct {
	flag  string
	glued bool
	apart bool
	after string
}

// passwordCommand is a command whose flags take a password, after its subcommand if it has one
// (docker login).
type passwordCommand struct {
	sub   string
	flags []passwordFlag
}

var (
	gluedP      = passwordCommand{flags: []passwordFlag{{flag: "-p", glued: true}}}
	eitherP     = passwordCommand{flags: []passwordFlag{{flag: "-p", glued: true, apart: true}}}
	loginP      = passwordCommand{sub: "login", flags: []passwordFlag{{flag: "-p", glued: true, apart: true}}}
	apartA      = passwordCommand{flags: []passwordFlag{{flag: "-a", apart: true}}}
	sqlcmdP     = passwordCommand{flags: []passwordFlag{{flag: "-P", glued: true, apart: true}}}
	smbclientU  = passwordCommand{flags: []passwordFlag{{flag: "-U", glued: true, apart: true, after: "%"}, {flag: "--user=", glued: true, after: "%"}, {flag: "--user", apart: true, after: "%"}}}
	ldapW       = passwordCommand{flags: []passwordFlag{{flag: "-w", glued: true, apart: true}}}
	sshKeygenNP = passwordCommand{flags: []passwordFlag{{flag: "-N", apart: true}, {flag: "-P", apart: true}}}
	ghSecretB   = passwordCommand{sub: "secret", flags: []passwordFlag{
		{flag: "-b", glued: true, apart: true}, {flag: "--body=", glued: true}, {flag: "--body", apart: true},
	}}
)

// passwordCommands are the commands whose flags of one letter take a password: mysql and its tools
// and 7z glued to -p; sshpass and the tools of MongoDB after -p; the login of docker and its kin,
// of Azure, OpenShift and Cloud Foundry, and twine after -p; sqlcmd after -P; zip after -P; the
// tools of LDAP after -w; ssh-keygen after -N or -P; redis-cli and httpie after -a (user:password);
// smbclient after the % of its user; the secret of GitHub that gh secret set takes as its body,
// whatever its name.
var passwordCommands = map[string]passwordCommand{
	"mysql": gluedP, "mysqldump": gluedP, "mysqladmin": gluedP, "mariadb": gluedP, "mariadb-dump": gluedP,
	"7z": gluedP, "7za": gluedP, "7zz": gluedP, "7zr": gluedP,
	"sshpass": eitherP, "mongosh": eitherP, "mongo": eitherP, "mongodump": eitherP, "mongorestore": eitherP,
	"mongoexport": eitherP, "mongoimport": eitherP, "mongostat": eitherP, "mongotop": eitherP, "mongofiles": eitherP,
	"docker": loginP, "podman": loginP, "nerdctl": loginP, "buildah": loginP, "skopeo": loginP, "helm": loginP,
	"az": loginP, "oc": loginP, "cf": loginP,
	"twine":  {flags: []passwordFlag{{flag: "-p", apart: true}}},
	"sqlcmd": sqlcmdP, "bcp": sqlcmdP,
	"zip": {flags: []passwordFlag{{flag: "-P", apart: true}}}, "unzip": {flags: []passwordFlag{{flag: "-P", apart: true}}},
	"ssh-keygen": sshKeygenNP, "smbclient": smbclientU,
	"redis-cli": apartA, "http": apartA, "https": apartA, "xh": apartA, "xhs": apartA,
	"gh": ghSecretB,
}

// passwordCommandSpan is a command of passwordCommands, or of the tools of LDAP, from its name
// on, and its arguments up to an unquoted pipe, semicolon or &&, over the lines a backslash
// continues.
var passwordCommandSpan = regexp.MustCompile(`^(?P<cmd>` + commandNames() + `|ldap[a-z]+)[ \t]+` +
	`(?P<args>(?:[^\n|;&"'\\]|\\[\s\S]|"(?:[^"\\\n]|\\.)*"|'[^'\n]*'|&[^&\n])*)`)

// commandNames is the alternation of the names of passwordCommands, the longest first.
func commandNames() string {
	names := make([]string, 0, len(passwordCommands))
	for name := range passwordCommands {
		names = append(names, regexp.QuoteMeta(name))
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	return strings.Join(names, "|")
}

var (
	spanCmdGroup  = passwordCommandSpan.SubexpIndex("cmd")
	spanArgsGroup = passwordCommandSpan.SubexpIndex("args")
)

// commandPrefixes are the names of passwordCommands and of the tools of LDAP that no other of them
// starts: every name of a command starts with one.
var commandPrefixes = func() []string {
	names := slices.AppendSeq([]string{"ldap"}, maps.Keys(passwordCommands))
	slices.Sort(names)
	var prefixes []string
	for _, name := range names {
		if len(prefixes) == 0 || !strings.HasPrefix(name, prefixes[len(prefixes)-1]) {
			prefixes = append(prefixes, name)
		}
	}
	return prefixes
}()

// commandStarts returns, in order, where a word of text starts with one of commandPrefixes: at
// its start, or after a blank, a separator of the shell, a quote or a slash. Searching for these
// literals spares running passwordCommandSpan from every byte of a long text.
func commandStarts(text string) []int {
	var starts []int
	for _, prefix := range commandPrefixes {
		for from := 0; ; {
			i := strings.Index(text[from:], prefix)
			if i < 0 {
				break
			}
			p := from + i
			if p == 0 || strings.IndexByte(" \t\n\f\r;&|(`\"'/", text[p-1]) >= 0 {
				starts = append(starts, p)
			}
			from = p + 1
		}
	}
	slices.Sort(starts)
	return slices.Compact(starts)
}

// passwordCommandNames are the literals one of which a text holds for redactShortPasswords to run.
var passwordCommandNames = []string{
	"mysql", "mariadb", "7z", "sshpass", "mongo", "login", "twine", "sqlcmd", "bcp", "zip", "ldap",
	"ssh-keygen", "smbclient", "redis-cli", "http", "xh", "gh ", "gh\t",
}

// redactShortPasswords redacts the passwords commands take after their flags of one letter, every
// such flag of the command, whatever the value starts with; a variable in their place stays.
func redactShortPasswords(text string) string {
	type span struct{ start, end int }
	var secrets []span
	pos := 0
	for _, start := range commandStarts(text) {
		if start < pos {
			continue
		}
		m := passwordCommandSpan.FindStringSubmatchIndex(text[start:])
		if m == nil {
			continue
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += start
			}
		}
		cmd := text[m[2*spanCmdGroup]:m[2*spanCmdGroup+1]]
		spec, ok := passwordCommands[cmd]
		if !ok {
			spec = ldapW
		}
		for _, v := range flagPasswords(text, m[2*spanArgsGroup], m[2*spanArgsGroup+1], spec) {
			secrets = append(secrets, span{v[0], v[1]})
		}
		pos = m[1]
	}
	if secrets == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, s := range secrets {
		b.WriteString(text[last:s.start])
		b.WriteString(capture.Marker("password"))
		last = s.end
	}
	b.WriteString(text[last:])
	return b.String()
}

// flagPasswords returns where the passwords the flags of spec take are among the arguments of a
// command, from start to end of text.
func flagPasswords(text string, start, end int, spec passwordCommand) [][2]int {
	return argPasswords(text, commandArgWords(text, start, end), spec)
}

// argPasswords returns where the passwords the flags of spec take are among args, where the
// arguments of a command are in text.
func argPasswords(text string, args [][2]int, spec passwordCommand) [][2]int {
	var values [][2]int
	subSeen := spec.sub == ""
	for k, w := range args {
		// A quoted word is its content: "-px" is -px.
		if word := text[w[0]:w[1]]; len(word) >= 2 && (word[0] == '"' || word[0] == '\'') && word[len(word)-1] == word[0] {
			w = [2]int{w[0] + 1, w[1] - 1}
		}
		word := text[w[0]:w[1]]
		subSeen = subSeen || word == spec.sub
		if !subSeen {
			continue
		}
		for _, f := range spec.flags {
			var v [2]int
			switch {
			case f.apart && word == f.flag && k+1 < len(args):
				v = args[k+1]
			case f.glued && len(word) > len(f.flag) && strings.HasPrefix(word, f.flag):
				// An equal sign may join a short flag and its value (-p=x).
				v = [2]int{w[0] + len(f.flag), w[1]}
				if text[v[0]] == '=' && f.flag[len(f.flag)-1] != '=' {
					v[0]++
				}
			default:
				continue
			}
			if v, ok := passwordValue(text, v, f.after); ok {
				values = append(values, v)
			}
		}
	}
	return values
}

// passwordValue returns where the password is in the value v of a flag, inside its quotes and
// after what it follows, or false when it holds none or a variable.
func passwordValue(text string, v [2]int, after string) ([2]int, bool) {
	value := text[v[0]:v[1]]
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		v = [2]int{v[0] + 1, v[1] - 1}
	}
	if after != "" {
		i := strings.Index(text[v[0]:v[1]], after)
		if i < 0 {
			return v, false
		}
		v[0] += i + len(after)
	}
	value = text[v[0]:v[1]]
	return v, value != "" && !reference(value)
}

// commandArgWords returns where the words of the arguments of a command are, from start to end of
// text: separated by blanks, a quoted part or an escaped character inside one.
func commandArgWords(text string, start, end int) [][2]int {
	var words [][2]int
	for i := start; i < end; {
		if c := text[i]; c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\\' && i+1 < end && text[i+1] == '\n' {
			i++
			if c == '\\' {
				i++
			}
			continue
		}
		w := i
		for i < end && text[i] != ' ' && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
			switch text[i] {
			case '"', '\'':
				q := text[i]
				i++
				for i < end && text[i] != q {
					if q == '"' && text[i] == '\\' {
						i++
					}
					i++
				}
				i = min(i+1, end)
			case '\\':
				i = min(i+2, end)
			default:
				i++
			}
		}
		words = append(words, [2]int{w, i})
	}
	return words
}

// htpasswdPattern finds htpasswd given its flags, then two or three arguments: the file (but with
// -n, which prints), the user, and the password with -b.
var htpasswdPattern = regexp.MustCompile(`(?:^|[\s;&|(])htpasswd(?P<flags>(?:[ \t]+-[A-Za-z]+)+)` +
	`[ \t]+` + commandWord + `[ \t]+` + commandWord + `(?:[ \t]+` + commandWord + `)?`)

// commandWord is a word of a command, quoted or bare, its value in a group.
const commandWord = `(?:"([^"\n]*)"|'([^'\n]*)'|([^\s"'|;&]+))`

// redactHtpasswd redacts the password htpasswd takes as an argument with -b: the second with -n,
// the third otherwise.
var redactHtpasswd = rule{re: htpasswdPattern, secret: func(text string, m []int) (int, int, string, bool) {
	flags := text[m[2]:m[3]]
	if !strings.Contains(flags, "b") {
		return 0, 0, "", false
	}
	word := 2
	if strings.Contains(flags, "n") {
		word = 1
	}
	for g := 2 + 3*word; g < 5+3*word; g++ {
		if m[2*g] >= 0 {
			value := text[m[2*g]:m[2*g+1]]
			return m[2*g], m[2*g+1], "password", value != "" && !reference(value)
		}
	}
	return 0, 0, "", false
}}.redact

// stdinCommand is a command that reads a password from its input: sudo -S, whatever its other
// flags, --password-stdin, --stdin, and chpasswd, which reads user:password.
const stdinCommand = `(?:(?:[^\s|;&<]*/)?sudo[ \t](?:[^\n|;&<]*?[ \t])?-[A-Za-z]*S\b|[^\n|;&<]*--(?:password-)?stdin\b|` +
	`(?:(?:[^\s|;&<]*/)?sudo[ \t]+)?(?:[^\s|;&<]*/)?(?P<chpasswd>chpasswd)\b)`

var (
	// pipedPassword is a password echoed or printed to a command that reads one from its input,
	// from the echo or the printf on.
	pipedPassword = regexp.MustCompile(`^(?:echo|printf)[ \t]+(?:-[neE]+[ \t]+)?(?:(?:"%s(?:\\n)?"|'%s(?:\\n)?')[ \t]+)?` +
		commandWord + `[ \t]*\|[ \t]*` + stdinCommand)
	// hereStringPassword finds a password given to a command that reads one from its input as a
	// here string (sudo -S apt update <<< 'x').
	hereStringPassword = regexp.MustCompile(`(?:^|[\s;&|(])` + stdinCommand + `[^\n|;&<]*<<<[ \t]*` + commandWord)
)

// redactStdinPasswords redacts the passwords echoed, printed or given as a here string to a command
// that reads one from its input; a variable in their place stays.
func redactStdinPasswords(text string) string {
	var secrets []secretSpan
	piped := stdinPassword(pipedPassword, 1)
	for _, start := range wordStarts(text, "echo", "printf") {
		if m := pipedPassword.FindStringSubmatchIndex(text[start:]); m != nil {
			for i := range m {
				if m[i] >= 0 {
					m[i] += start
				}
			}
			if s, e, family, ok := piped(text, m); ok {
				secrets = append(secrets, secretSpan{s, e, family})
			}
		}
	}
	text = replaceSpans(text, secrets)
	if !strings.Contains(text, "<<<") {
		return text
	}
	return rule{re: hereStringPassword, secret: stdinPassword(hereStringPassword, hereStringPassword.NumSubexp()-2)}.redact(text)
}

// isWordByte reports whether c is a letter, a digit or an underscore.
func isWordByte(c byte) bool {
	return isLetter(c) || '0' <= c && c <= '9' || c == '_'
}

// wordStarts returns, in order, where a word of text starts with one of words, after no letter,
// digit or underscore.
func wordStarts(text string, words ...string) []int {
	var starts []int
	for _, word := range words {
		for from := 0; ; {
			i := strings.Index(text[from:], word)
			if i < 0 {
				break
			}
			if p := from + i; p == 0 || !isWordByte(text[p-1]) {
				starts = append(starts, p)
			}
			from += i + 1
		}
	}
	slices.Sort(starts)
	return starts
}

// stdinPassword returns the secret of a rule of re, whose three groups from first are the word a
// command reads: the password, or what follows the user and its colon for chpasswd.
func stdinPassword(re *regexp.Regexp, first int) func(text string, m []int) (int, int, string, bool) {
	chpasswd := re.SubexpIndex("chpasswd")
	return func(text string, m []int) (int, int, string, bool) {
		for g := first; g < first+3; g++ {
			if m[2*g] < 0 {
				continue
			}
			start, end := m[2*g], m[2*g+1]
			if m[2*chpasswd] >= 0 {
				if colon := strings.IndexByte(text[start:end], ':'); colon >= 0 {
					start += colon + 1
				}
			}
			value := text[start:end]
			return start, end, "password", value != "" && !reference(value)
		}
		return 0, 0, "", false
	}
}
