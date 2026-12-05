// Package patterns is the secret filter that recognizes secrets by their known formats: private
// keys, the tokens and keys of the main providers by their prefixes, credentials in headers and
// URLs, and the values of assignments whose name says secret.
package patterns

import (
	"regexp"
	"strings"

	"github.com/hubloo/remember/internal/capture"
)

type patterns struct{}

// New returns the SecretFilter of the known formats of secrets.
func New() capture.SecretFilter {
	return patterns{}
}

// Redact applies the rules in order: the private keys first, whose blocks hold anything, then the
// formats with a prefix of their own, then the credentials recognized by their context, so that a
// secret is named after its most precise family and never redacted twice.
func (p patterns) Redact(text string) string {
	for _, redact := range redactors {
		text = redact(text)
	}
	return text
}

// NamesSecretFile finds a .env file or a variant of it in the input of a tool: every value such a
// file holds is a secret, under any name.
func (p patterns) NamesSecretFile(input string) bool {
	return envFile.MatchString(input)
}

// envFile finds the name of a .env file, of a variant of it (.env.local, .env.production), or a
// glob that matches them (.env*, .env.*, .env.{local,prod}), as a path, a word of a command or the
// glob of a search; never a folder of that name (.env/bin/python), a .envrc, nor the env of
// process.env.
var envFile = regexp.MustCompile(`(?:^|[\s"'` + "`" + `=:/\\(,;|&<>{])\.env` +
	`(?:[*?]|\.[A-Za-z0-9_*?-]+|\.?\{[^{}\s"'` + "`" + `]*\}|\.?\[[^\]\s"'` + "`" + `]*\])*` +
	`(?:$|[\s"'` + "`" + `),;|&<>:\\\]}])`)

// rule recognizes one family of secrets: re finds the candidates, and secret says which part of a
// candidate is a secret and of which family, or that the candidate is none.
type rule struct {
	re     *regexp.Regexp
	secret func(text string, m []int) (start, end int, family string, ok bool)
}

// redact replaces the secrets the rule finds in text by the markers of their families.
func (r rule) redact(text string) string {
	matches := r.re.FindAllStringSubmatchIndex(text, -1)
	if matches == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end, family, ok := r.secret(text, m)
		if !ok {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(capture.Marker(family))
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}

// format redacts with a rule whose group of re is a secret of family whenever accept, when given,
// takes the submatches of the candidate.
func format(family, re string, group int, accept func(submatches []string) bool) func(text string) string {
	return rule{
		re: regexp.MustCompile(re),
		secret: func(text string, m []int) (int, int, string, bool) {
			if accept != nil && !accept(submatches(text, m)) {
				return 0, 0, "", false
			}
			return m[2*group], m[2*group+1], family, true
		},
	}.redact
}

// submatches are the texts of the groups of the match m in text, empty for a group that matched
// nothing.
func submatches(text string, m []int) []string {
	subs := make([]string, len(m)/2)
	for i := range subs {
		if m[2*i] >= 0 {
			subs[i] = text[m[2*i]:m[2*i+1]]
		}
	}
	return subs
}

// pemHeader is the first or last line of a private key in PEM: RSA, EC, DSA, OpenSSH, PKCS #8,
// encrypted or not, and PGP.
const pemHeader = `[A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`

// redactors replace the secrets of their families in a text by their markers, in order.
var redactors = []func(text string) string{
	// A whole block, from its first line to its last, whatever it holds: its headers, its lines
	// of base64, the escaped newlines of a key inside a JSON string. A block whose end was cut
	// away is redacted as far as its lines of base64 go, by a pass of its own: in one expression,
	// each first line without a last would be read to the end of the text, a text full of them
	// read once per first line.
	format("private key", `(?s:-----BEGIN `+pemHeader+`.*?-----END `+pemHeader+`)`, 0, nil),
	format("private key", `-----BEGIN `+pemHeader+
		`(?:(?:\r?\n|\\r?\\n)+(?:[A-Za-z0-9+/=]+|(?:Proc-Type|DEK-Info|Comment): [^\r\n\\]*))*`, 0, nil),
	// The id of a long-term key (AKIA) or of temporary credentials (ASIA), and the like.
	format("aws access key id", `\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`, 0, nil),
	// A secret key has no prefix of its own: 40 characters of base64 that only the name before
	// them tells from a commit hash, in a credentials file, a variable, a JSON answer of the AWS
	// command line or its configure set.
	format("aws secret key", `(?i)(?:aws_?secret_?(?:access_?)?key|secret_?access_?key)`+quote+
		`(?:[ \t]*[:=][ \t]*|[ \t]+)`+quote+
		`([A-Za-z0-9/+]{40})(?:[^A-Za-z0-9/+=]|$)`, 1, nil),
	// The tokens of a person, of OAuth, of a user to server or server to server App, refresh
	// tokens, and the fine-grained tokens of a person.
	format("github token", `\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{22,255})\b`, 0, nil),
	// The keys of the API, of its administration, and the tokens of a login. Before the keys of
	// OpenAI, which share their sk- prefix.
	format("anthropic key", `\bsk-ant-[A-Za-z0-9_-]{20,}`, 0, nil),
	// The keys of a project, of a service account, of the administration, and the older keys of a
	// user. Their prefix is short enough to start a name in ordinary code (sk-loading-spinner):
	// only a random body is a key.
	format("openai key", `\bsk-(?:proj-|svcacct-|admin-)?([A-Za-z0-9_-]{20,})`, 0,
		func(subs []string) bool { return random(subs[1]) }),
	// The tokens of a bot, a user, an app, a workspace, a refresh (xoxe-, and xoxe. before the token
	// it refreshes), and the tokens of an app.
	format("slack token", `\b(?:(?:xoxe\.)?xox[abeoprs]-[A-Za-z0-9-]{10,}|xapp-[0-9]-[A-Za-z0-9-]{10,})`, 0, nil),
	// The secret and restricted keys of live mode; those of test mode move no money and the
	// publishable keys are public.
	format("stripe key", `\b[rs]k_live_[A-Za-z0-9]{20,}`, 0, nil),
	format("google api key", `\bAIza[0-9A-Za-z_-]{35}`, 0, nil),
	// The access tokens of npm, granular or classic, which publish packages under the name of
	// their owner.
	format("npm token", `\bnpm_[A-Za-z0-9]{36}\b`, 0, nil),
	// The tokens of a person, of a deployment and of a runner of GitLab.
	format("gitlab token", `\bgl(?:pat|dt|rt)-[A-Za-z0-9_-]{20,}`, 0, nil),
	// The access tokens of Hugging Face. Its prefix also starts names of code (hf_hub_download):
	// only a long run of letters of both cases is a token.
	format("hugging face token", `\bhf_([A-Za-z0-9]{30,})`, 0,
		func(subs []string) bool { return mixedCase(subs[1]) }),
	// The secrets that sign the webhooks of Stripe, and of the services that sign them alike (Svix):
	// whoever holds one forges the events an application trusts.
	format("webhook secret", `\bwhsec_[A-Za-z0-9+/=]{24,}`, 0, nil),
	// The secret of an OAuth client of Google, in the client_secret.json it downloads.
	format("google oauth secret", `\bGOCSPX-[A-Za-z0-9_-]{28}`, 0, nil),
	// The URL of a webhook of Slack or of Discord is its own secret: whoever has it posts to the
	// channel. The whole URL goes, its path holding the secret.
	format("slack webhook", `\bhttps://hooks\.slack\.com/(?:services|workflows|triggers)/[A-Za-z0-9_/-]+`, 0, nil),
	format("discord webhook", `\bhttps://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]+`, 0, nil),
	// A JSON Web Token: its header and its claims are JSON objects in base64url, which starts
	// with eyJ; its signature, empty when it is unsigned.
	format("jwt", `\beyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`, 0, nil),
	// The credentials of an Authorization header, as a request writes it, curl -v prints it, or
	// code sets it. A variable in their place ($TOKEN, ${token}) is no secret and stays.
	format("bearer token", authorization+`(?:bearer|token)[ \t]+(`+base64Chars+`)`, 1, nil),
	format("basic credentials", authorization+`basic[ \t]+(`+base64Chars+`)`, 1, nil),
	// The user and the password of a URL, of any scheme: a database, a broker, a clone over HTTPS.
	// A password left unencoded may hold an @: it runs to the last one before the path, the query,
	// the fragment, a blank or a quote. A user alone (ssh://git@host) is no secret, nor a password
	// a variable holds.
	format("url credentials", "\\b[A-Za-z][A-Za-z0-9+.-]*://([^\\s/?#@:\"'`<>\\[\\]]*:([^\\s/?#\"'`<>\\[\\]]+))@", 1,
		func(subs []string) bool { return !reference(subs[2]) }),
	// The flags of a command line given their value after a blank, and the password of curl.
	redactFlags,
	redactCurlUser,
	// Last, what only a name says is a secret, wherever no rule above recognized it.
	redactAssignments,
}

// reference reports whether value names a secret kept elsewhere rather than holds one: a variable
// of the shell or of a template, a verb of a format (%s, %(password)s), but not a password whose
// first character is percent-encoded (%40).
func reference(value string) bool {
	if strings.HasPrefix(value, "$") || strings.HasPrefix(value, "{") ||
		strings.Contains(value, "${") || strings.Contains(value, "{{") {
		return true
	}
	return len(value) > 1 && value[0] == '%' && (value[1] == '(' || isLetter(value[1]))
}

func isLetter(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}

// authorization is the name of an Authorization header, or of a proxy, and what separates it from
// its value, quotes included, escaped in a JSON string or not.
const authorization = `(?i)\b(?:proxy-)?authorization` + quote + `[ \t]*[:=][ \t]*` + quote

// base64Chars are the characters of a token in base64, base64url or hexadecimal.
const base64Chars = `[A-Za-z0-9._~+/=-]+`

// mixedCase reports whether s mixes upper and lower case letters, as a random string of letters of
// some length does and a name in snake case does not.
func mixedCase(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool { return 'A' <= c && c <= 'Z' }) &&
		strings.ContainsFunc(s, func(c rune) bool { return 'a' <= c && c <= 'z' })
}

// random reports whether s mixes digits, upper and lower case letters, as a random string of some
// length does and the words of a name do not.
func random(s string) bool {
	var digit, upper, lower bool
	for _, c := range s {
		switch {
		case '0' <= c && c <= '9':
			digit = true
		case 'A' <= c && c <= 'Z':
			upper = true
		case 'a' <= c && c <= 'z':
			lower = true
		}
	}
	return digit && upper && lower
}
