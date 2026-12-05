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
// secret is named after its most precise family and never redacted twice. It first removes the
// codes of a terminal (colours, links), which come between a name and its value in the output of a
// search or a log, and say nothing a trace keeps.
func (p patterns) Redact(text string) string {
	if strings.Contains(text, "\x1b") {
		text = terminalCodes.ReplaceAllString(text, "")
	}
	for _, redact := range redactors {
		text = redact(text)
	}
	return text
}

// terminalCodes are the escapes of a terminal: a sequence of control (colours, styles, moves of the
// cursor), an operating system command (a link, a title), the choice of a character set (tput sgr0
// makes ESC ( B), the save and the restore of the cursor, the modes of the keypad, the reset, the
// moves of a line (ESC M), and last an escape that starts none of them. Each goes without a trace,
// as a highlight splits a word (DB_\x1b[31mPASS\x1b[mWORD) and an escape a value.
var terminalCodes = regexp.MustCompile(`\x1b\[[0-9;:?<=>]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|` +
	`\x1b[()*+][0-9A-Za-z]|\x1b[78=>cDEHM]|\x1b`)

// NamesSecretFile finds, in the input of a tool, a file whose content is secret under any name (a
// .env file, credentials, a private key, a state of Terraform), or a command that prints secrets
// (kubectl get secret, vault kv get, gcloud auth print-access-token, terraform output -json).
func (p patterns) NamesSecretFile(input string) bool {
	if envFile.MatchString(input) || secretFile.MatchString(input) || secretCommand.MatchString(input) {
		return true
	}
	for _, m := range namedEnvFile.FindAllStringSubmatch(input, -1) {
		if !envObjects[m[1]] {
			return true
		}
	}
	return false
}

const (
	// fileStart and fileEnd are what may come before and after the name of a file: the start or
	// the end of a path, of a word of a command, of a string or of a glob.
	fileStart = `(?:^|[\s"'` + "`" + `=:/\\(,;|&<>{])`
	fileEnd   = `(?:$|[\s"'` + "`" + `),;|&<>:\\\]}])`
)

// envFile finds the name of a .env file, of a variant of it (.env.local, .env-production,
// .env_local), or a glob that matches them (.env*, .env.*, .env.{local,prod}), as a path, a word of
// a command or the glob of a search; never a folder of that name (.env/bin/python), nor the env of
// process.env.
var envFile = regexp.MustCompile(fileStart + `\.env` +
	`(?:[*?]|[._-][A-Za-z0-9_*?-]+|\.?\{[^{}\s"'` + "`" + `]*\}|\.?\[[^\]\s"'` + "`" + `]*\])*` + fileEnd)

// secretFile finds the name of a file that holds secrets under any name: the credentials of a
// machine, of Git, of PostgreSQL, of AWS, of Docker, of Kubernetes; the environment of direnv; a
// private key of SSH, in PEM, PKCS #12 or PuTTY; the state of Terraform; the master key of Rails;
// the client secret Google gives. A public key (id_rsa.pub) is none.
var secretFile = regexp.MustCompile(fileStart + `(?:\.netrc|_netrc|\.pgpass|\.git-credentials|\.aws/credentials|` +
	`\.docker/config\.json|\.kube/config|\.envrc|master\.key|id_(?:rsa|dsa|ecdsa|ed25519)(?:_sk)?|` +
	`\.ssh/id_[A-Za-z0-9_-]+|[^\s"'` + "`" + `/\\]+\.(?:pem|key|p12|pfx|ppk|tfstate(?:\.backup)?)|` +
	`client_secret[^\s"'` + "`" + `/\\]*\.json)` + fileEnd)

// namedEnvFile finds a file of an environment named name.env (app.env), the name in its group.
var namedEnvFile = regexp.MustCompile(fileStart + `([A-Za-z0-9_.-]+)\.env` + fileEnd)

// envObjects are the objects of code whose env holds the environment rather than names a file.
var envObjects = map[string]bool{"process": true, "import.meta": true, "Deno": true, "Bun": true}

// secretCommand finds a command that prints secrets: a Secret of Kubernetes or OpenShift, whatever
// flags or other kinds come between, by kubectl or its alias k; a secret of AWS Secrets Manager, a
// parameter of SSM decrypted, a secret setting of the AWS command line, the password of ECR; a
// secret of Google Secret Manager, a token gcloud prints; a secret, a login or a token of Vault; an
// item of 1Password, of pass, of Bitwarden; a password of the keychain of macOS; the keys of an
// account of Azure, a secret of Key Vault; the outputs of Terraform in JSON or raw, which show the
// sensitive ones; the token of Fly or of Heroku; a secret of Doppler; a file sops decrypts; a key
// openssl or WireGuard makes.
var secretCommand = regexp.MustCompile(`\b(?:kubectl|oc|k)[ \t](?:[^\n|;&]*[ \t])?get[ \t]+(?:[^\n|;&]*[ \t,/])?(?i:secrets?)(?:[^A-Za-z0-9_-]|$)|` +
	`\baws[ \t](?:[^\n|;&]*[ \t])?secretsmanager[ \t]+(?:batch-)?get-secret-value\b|` +
	`\baws[ \t](?:[^\n|;&]*[ \t])?ssm[ \t]+get-parameters?(?:-by-path)?\b[^\n|;&]*--with-decryption|` +
	`\baws[ \t](?:[^\n|;&]*[ \t])?configure[ \t]+get[ \t]+[^\s"']*(?:secret|token)|` +
	`\baws[ \t](?:[^\n|;&]*[ \t])?ecr(?:-public)?[ \t]+get-login-password\b|` +
	`\bgcloud[ \t](?:[^\n|;&]*[ \t])?secrets[ \t]+versions[ \t]+access\b|` +
	`\bgcloud[ \t](?:[^\n|;&]*[ \t])?auth[ \t]+(?:application-default[ \t]+)?print-[a-z-]*token\b|` +
	`\bvault[ \t]+(?:kv[ \t]+get|read|login|token[ \t]+create)\b|` +
	`\bop[ \t]+(?:read|item[ \t]+get)\b|` +
	`\bpass[ \t]+show\b|` +
	`\bbw[ \t]+get\b|` +
	`\bsecurity[ \t]+find-[a-z-]+-password\b|` +
	`\baz[ \t](?:[^\n|;&]*[ \t])?keys[ \t]+list\b|` +
	`\baz[ \t](?:[^\n|;&]*[ \t])?keyvault[ \t]+secret[ \t]+(?:show|download)\b|` +
	`\bterraform[ \t](?:[^\n|;&]*[ \t])?output\b[^\n|;&]*[ \t]-(?:json|raw)\b|` +
	`\bfly(?:ctl)?[ \t]+auth[ \t]+token\b|` +
	`\bheroku[ \t]+auth:token\b|` +
	`\bdoppler[ \t](?:[^\n|;&]*[ \t])?secrets[ \t]+(?:get|download)\b|` +
	`\bsops[ \t](?:[^\n|;&]*[ \t])?(?:-d|--decrypt|decrypt)\b|` +
	`\bopenssl[ \t]+rand\b|` +
	`\bwg[ \t]+genkey\b`)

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

// redactors replace the secrets of their families in a text by their markers, in order. Each
// runs only on a text that holds a literal its secrets need: most texts hold none, and a search
// for a literal is far faster than one for an expression.
var redactors = []func(text string) string{
	// A whole block, from its first line to its last, whatever it holds: its headers, its lines
	// of base64, the escaped newlines of a key inside a JSON string. A block whose end was cut
	// away is redacted as far as its lines of base64 go, by a pass of its own: in one expression,
	// each first line without a last would be read to the end of the text, a text full of them
	// read once per first line. Its lines may be indented, or numbered as cat -n, a read or a
	// search prints them. A block whose start was cut away is redacted back from its last line.
	ifAny(pemBegin, format("private key", `(?s:-----BEGIN `+pemHeader+`.*?-----END `+pemHeader+`)`, 0, nil)),
	ifAny(pemBegin, format("private key", `-----BEGIN `+pemHeader+
		`(?:[ \t]*(?:\r?\n|(?:\\r)?\\n)+`+pemLinePrefix+`(?:`+armorHeader+`[^\r\n\\]*|[A-Za-z0-9+/=]+))*`, 0, nil)),
	ifAny(pemEnd, redactKeyTails),
	// A key in PEM encoded once more in base64, as the client-key-data of a kubeconfig: the
	// base64 of its first line starts it, on one line or wrapped as base64 and openssl wrap it,
	// its lines indented or numbered as those of a key in PEM may be.
	ifAny([]string{"LS0tLS1CRUdJTi"}, format("private key",
		`LS0tLS1CRUdJTi[A-Za-z0-9+/=]{16,}(?:\r?\n`+pemLinePrefix+`[A-Za-z0-9+/=]{16,})*`, 0, nil)),
	// A secret key right after the id of its key, as the accessKeys.csv of the console writes it.
	ifAny([]string{"AKIA", "ASIA"}, format("aws secret key",
		`\b(?:AKIA|ASIA)[A-Z0-9]{16}[\s,;:|"']+([A-Za-z0-9/+]{40})(?:[^A-Za-z0-9/+=]|$)`, 1, nil)),
	byLines([]string{"akia", "asia"}, redactAWSLineSecrets),
	ifAny([]string{"SecureString"}, redactSecureStrings),
	// The id of a long-term key (AKIA) or of temporary credentials (ASIA), and the like.
	ifAny([]string{"AKIA", "ASIA", "ABIA", "ACCA"}, format("aws access key id", `\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`, 0, nil)),
	// A secret key has no prefix of its own: 40 characters of base64 that only the name before
	// them tells from a commit hash, in a credentials file, a variable, a JSON answer of the AWS
	// command line or its configure set.
	ifAnyFold([]string{"secret"}, format("aws secret key", `(?i)(?:aws_?secret_?(?:access_?)?key|secret_?access_?key)[_A-Za-z0-9]*`+quote+
		`(?:[ \t]*[:=][ \t]*|[ \t]+)`+quote+
		`([A-Za-z0-9/+]{40})(?:[^A-Za-z0-9/+=]|$)`, 1, nil)),
	// The tokens of a person, of OAuth, of a user to server or server to server App, refresh
	// tokens, and the fine-grained tokens of a person.
	ifAny([]string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		format("github token", `\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{22,255})\b`, 0, nil)),
	// The keys of the API, of its administration, and the tokens of a login. Before the keys of
	// OpenAI, which share their sk- prefix.
	ifAny([]string{"sk-ant-"}, format("anthropic key", `\bsk-ant-[A-Za-z0-9_-]{20,}`, 0, nil)),
	// The keys of a project, of a service account, of the administration, and the older keys of a
	// user. Their prefix is short enough to start a name in ordinary code (sk-loading-spinner):
	// only a random body is a key.
	ifAny([]string{"sk-"}, format("openai key", `\bsk-(?:proj-|svcacct-|admin-)?([A-Za-z0-9_-]{20,})`, 0,
		func(subs []string) bool { return random(subs[1]) })),
	// The tokens of a bot, a user, an app, a workspace, a refresh (xoxe-, and xoxe. before the token
	// it refreshes), of the client and of the cookie of a browser (xoxc-, xoxd-, which may be
	// percent-encoded), and the tokens of an app.
	ifAny([]string{"xox", "xapp-"},
		format("slack token", `\b(?:(?:xoxe\.)?xox[abcdeoprs]-[A-Za-z0-9%/+=-]{10,}|xapp-[0-9]-[A-Za-z0-9-]{10,})`, 0, nil)),
	// The secret and restricted keys of live mode; those of test mode move no money and the
	// publishable keys are public.
	ifAny([]string{"k_live_"}, format("stripe key", `\b[rs]k_live_[A-Za-z0-9]{20,}`, 0, nil)),
	ifAny([]string{"AIza"}, format("google api key", `\bAIza[0-9A-Za-z_-]{35}`, 0, nil)),
	// The access tokens of npm, granular or classic, which publish packages under the name of
	// their owner.
	ifAny([]string{"npm_"}, format("npm token", `\bnpm_[A-Za-z0-9]{36}\b`, 0, nil)),
	// A pairing code of Remember, which `remember pair` prints on the server and `remember join`
	// takes: whoever reads it before it serves pairs a machine of theirs for the person it was made
	// for. It never leaves the session where it was typed.
	ifAny([]string{"remember1:"}, format("pairing code", `\bremember1:[A-Za-z0-9_-]+`, 0, nil)),
	// The tokens of a person, of a deployment, of a runner, of a trigger, of a job, of a login by
	// SSO, and the secrets of an OAuth application of GitLab.
	ifAny([]string{"glpat-", "gldt-", "glrt-", "glptt-", "glcbt-", "glsoat-", "gloas-"},
		format("gitlab token", `\bgl(?:pat|dt|rt|ptt|cbt|soat|oas)-[A-Za-z0-9_.-]{20,}`, 0, nil)),
	// The access tokens of Hugging Face. Its prefix also starts names of code (hf_hub_download):
	// only a long run of letters of both cases is a token.
	ifAny([]string{"hf_"}, format("hugging face token", `\bhf_([A-Za-z0-9]{30,})`, 0,
		func(subs []string) bool { return mixedCase(subs[1]) })),
	// The secrets that sign the webhooks of Stripe, and of the services that sign them alike (Svix):
	// whoever holds one forges the events an application trusts.
	ifAny([]string{"whsec_"}, format("webhook secret", `\bwhsec_[A-Za-z0-9+/=]{24,}`, 0, nil)),
	// The secret of an OAuth client of Google, in the client_secret.json it downloads.
	ifAny([]string{"GOCSPX-"}, format("google oauth secret", `\bGOCSPX-[A-Za-z0-9_-]{28}`, 0, nil)),
	// The tokens and keys of more providers, each by its prefix: the access tokens of Google
	// OAuth, the tokens of Vault (service, batch, recovery), SendGrid, PyPI, Docker Hub,
	// DigitalOcean, Shopify, Linear, age, Postman, Atlassian, Bitbucket, Sentry, Grafana,
	// Tailscale, Databricks.
	ifAny([]string{"ya29."}, format("google oauth token", `\bya29\.[A-Za-z0-9_-]{20,}`, 0, nil)),
	ifAny([]string{"hvs.", "hvb.", "hvr."}, format("vault token", `\bhv[sbr]\.[A-Za-z0-9_-]{20,}`, 0, nil)),
	ifAny([]string{"SG."}, format("sendgrid key", `\bSG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`, 0, nil)),
	ifAny([]string{"pypi-AgE"}, format("pypi token", `\bpypi-AgE[A-Za-z0-9_-]{20,}`, 0, nil)),
	ifAny([]string{"dckr_pat_"}, format("docker token", `\bdckr_pat_[A-Za-z0-9_-]{20,}`, 0, nil)),
	ifAny([]string{"_v1_"}, format("digitalocean token", `\bdo[opr]_v1_[A-Za-z0-9]{20,}`, 0, nil)),
	ifAny([]string{"shpat_", "shpss_", "shpca_", "shppa_"}, format("shopify token", `\bshp(?:at|ss|ca|pa)_[A-Za-z0-9]{20,}`, 0, nil)),
	ifAny([]string{"lin_api_"}, format("linear key", `\blin_api_[A-Za-z0-9]{20,}`, 0, nil)),
	ifAny([]string{"AGE-SECRET-KEY-1"}, format("age key", `\bAGE-SECRET-KEY-1[A-Z0-9]{20,}`, 0, nil)),
	ifAny([]string{"PMAK-"}, format("postman key", `\bPMAK-[A-Za-z0-9-]{20,}`, 0, nil)),
	ifAny([]string{"ATATT3"}, format("atlassian token", `\bATATT3[A-Za-z0-9_=-]{20,}`, 0, nil)),
	ifAny([]string{"ATBB"}, format("bitbucket token", `\bATBB[A-Za-z0-9]{20,}`, 0, nil)),
	ifAny([]string{"sntrys_", "sntryu_"}, format("sentry token", `\bsntry[su]_[A-Za-z0-9+/=_.-]{20,}`, 0, nil)),
	ifAny([]string{"glsa_", "glc_"}, format("grafana token", `\bgl(?:sa|c)_[A-Za-z0-9_+/=-]{20,}`, 0, nil)),
	ifAny([]string{"tskey-"}, format("tailscale key", `\btskey-[A-Za-z0-9-]{20,}`, 0, nil)),
	ifAny([]string{"dapi"}, format("databricks token", `\bdapi[a-f0-9]{32}(?:-[0-9]+)?\b`, 0, nil)),
	// The signature of a signed URL of Azure, S3 or Cloud Storage, and the session token of S3:
	// whoever has the URL reads or writes what it names until it expires. A signature redacted
	// already, as a text read twice has it, stays as it is.
	ifAnyFold([]string{"sig=", "-signature=", "-security-token="}, format("url signature",
		`(?i)[?&](?:sig|x-amz-signature|x-amz-security-token|x-goog-signature)=([^&\s"'#<>]+)`, 1,
		func(s []string) bool { return !strings.HasPrefix(s[1], "[redacted") })),
	// The URL of a webhook of Slack or of Discord is its own secret: whoever has it posts to the
	// channel. The whole URL goes, its path holding the secret.
	ifAny([]string{"hooks.slack.com/"},
		format("slack webhook", `\bhttps://hooks\.slack\.com/(?:services|workflows|triggers)/[A-Za-z0-9_/-]+`, 0, nil)),
	ifAny([]string{"/api/webhooks/"},
		format("discord webhook", `\bhttps://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]+`, 0, nil)),
	// The URL of an incoming webhook of Microsoft Teams, which posts to its channel as well.
	ifAny([]string{".webhook.office.com/", "outlook.office.com/webhook/", "outlook.office365.com/webhook/"},
		format("teams webhook", `\bhttps://(?:[A-Za-z0-9-]+\.webhook\.office\.com/webhookb2|outlook\.office(?:365)?\.com/webhook)/`+
			`[^\s"'<>]+`, 0, nil)),
	// The token of a bot of Telegram, in the URL of its API: whoever has it speaks as the bot.
	ifAny([]string{"bot"}, format("telegram token", `\bbot([0-9]{6,}:[A-Za-z0-9_-]{30,})`, 1, nil)),
	// A JSON Web Token: its header and its claims are JSON objects in base64url, which starts
	// with eyJ; its signature, empty when it is unsigned.
	ifAny([]string{"eyJ"}, format("jwt", `\beyJ[A-Za-z0-9_-]{5,}\.eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`, 0, nil)),
	// The credentials of an Authorization header, as a request writes it, curl -v prints it, or
	// code sets it, of any scheme or of none, and a bearer token wherever it is, but for a word of
	// lower case letters, as prose writes after bearer. A variable in their place ($TOKEN,
	// ${token}) is no secret and stays.
	ifAnyFold([]string{"authorization"}, rule{re: authorizationPattern, secret: authorized}.redact),
	ifAnyFold([]string{"bearer"}, format("bearer token", "(?i)\\bbearer[ \t]+([^\\s\"'`\\\\${+\\[][^\\s\"'`\\\\]{7,})", 1,
		func(subs []string) bool { return !onlyLetters(subs[1]) || strings.ToLower(subs[1]) != subs[1] })),
	// The values of cookies: a header, curl, a cookies file.
	ifAnyFold([]string{"cookie", "-b"}, redactCookies),
	ifAny([]string{"\tTRUE\t", "\tFALSE\t"}, format("cookie", cookiesFile.String(), 1, nil)),
	// The user and the password of a URL, of any scheme: a database, a broker, a clone over HTTPS.
	// A password left unencoded may hold an @, a slash, a question mark or a number sign: it runs
	// to the last @ before a blank or a quote. A port is no password (host:8080/users/@me), a user
	// alone (ssh://git@host) is no secret unless it reads as a token, nor a password a variable
	// holds. The data source of the MySQL driver of Go names its user and its password the same
	// way, before the protocol of its address.
	ifAny([]string{"://"}, format("url credentials", "\\b[A-Za-z][A-Za-z0-9+.-]*://([^\\s/?#@:\"'`<>\\[\\]]*:([^\\s\"'`<>]+))@", 1,
		func(subs []string) bool { return !reference(subs[2]) && !port.MatchString(subs[2]) })),
	ifAny([]string{"://"}, format("url credentials", "\\b[A-Za-z][A-Za-z0-9+.-]*://([A-Za-z0-9_-]{20,})@", 1,
		func(subs []string) bool { return opaque(subs[1]) })),
	ifAny([]string{"@tcp(", "@tcp6(", "@unix("}, format("url credentials", "(?:^|[\\s\"'`=])([^\\s:@/\"'`()]+:([^\\s\"'`]+))@(?:tcp6?|unix)\\(", 1,
		func(subs []string) bool { return !reference(subs[2]) })),
	// The flags of a command line given their value after a blank, and the password of curl.
	byLines(secretWords, redactFlags),
	ifAny([]string{"curl"}, redactCurlUser),
	ifAny(passwordCommandNames, redactShortPasswords),
	ifAny([]string{"htpasswd"}, redactHtpasswd),
	redactArgArrays,
	ifAny([]string{"sudo", "stdin", "chpasswd"}, redactStdinPasswords),
	// Last, what only a name says is a secret, wherever no rule above recognized it: as the next
	// argument of a call, after a separator or after blanks, and what the data of a Secret of
	// Kubernetes holds.
	byLines(secretWords, redactArguments),
	ifAnyFold([]string{"value"}, ifAnyFold([]string{"name", "key"}, redactSiblings)),
	ifAnyFold(secretWords, redactSecretObjects),
	ifAnyFold([]string{"cookies"}, redactCookieArrays),
	redactBlockScalars,
	ifAny([]string{"</"}, redactXML),
	ifAnyFold([]string{"password", "identified"}, redactSQLPasswords),
	ifAnyFold([]string{"insert", "replace"}, redactSQLInserts),
	ifAnyFold([]string{"auth"}, redactBasicAuth),
	// French prose before the rules of English, which would read a word after a name as its value
	// (le token v2 est x) and leave the French no name to read.
	byLinesWhere(frenchLine, redactFrenchProse),
	byLines(secretWords, redactAssignments),
	byLines(secretWords, redactBlankAssignments),
	ifAny([]string{"Secret"}, redactKubernetesSecrets),
	// Last of all, the tokens that look generated, which no rule above named.
	redactRandomTokens,
}

// pemBegin and pemEnd are what start and end a private key in PEM.
var (
	pemBegin = []string{"-----BEGIN "}
	pemEnd   = []string{"-----END "}
)

// ifAny returns redact, run only on a text that holds one of literals.
func ifAny(literals []string, redact func(text string) string) func(text string) string {
	return func(text string) string {
		for _, l := range literals {
			if strings.Contains(text, l) {
				return redact(text)
			}
		}
		return text
	}
}

// ifAnyFold returns redact, run only on a text that holds one of words, in lower case, in any case.
func ifAnyFold(words []string, redact func(text string) string) func(text string) string {
	return func(text string) string {
		if holdsAny(text, words) {
			return redact(text)
		}
		return text
	}
}

// secretWords are the words, one of which every name that says secret holds (secretName).
var secretWords = []string{"pass", "pw", "secret", "token", "key", "credential", "auth", "pat"}

// byLines returns redact, run only on the lines of a text that hold one of words in any case: an
// assignment or a flag never spans two lines, and most lines name no secret.
func byLines(words []string, redact func(text string) string) func(text string) string {
	return byLinesWhere(func(line string) bool { return holdsAny(line, words) }, redact)
}

// byLinesWhere returns redact, run only on the lines of a text that keep says it may change.
func byLinesWhere(keep func(line string) bool, redact func(text string) string) func(text string) string {
	return func(text string) string {
		var b strings.Builder
		last := 0
		for start := 0; start < len(text); {
			end := strings.IndexByte(text[start:], '\n')
			if end < 0 {
				end = len(text)
			} else {
				end += start
			}
			if line := text[start:end]; keep(line) {
				if redacted := redact(line); redacted != line {
					b.WriteString(text[last:start])
					b.WriteString(redacted)
					last = end
				}
			}
			start = end + 1
		}
		if b.Len() == 0 {
			return text
		}
		b.WriteString(text[last:])
		return b.String()
	}
}

// holdsAny reports whether text holds one of words, in lower case ASCII, in any case.
func holdsAny(text string, words []string) bool {
	for _, w := range words {
		if holdsFrom(text, w, w[0]) || isLower(w[0]) && holdsFrom(text, w, w[0]-'a'+'A') {
			return true
		}
	}
	return false
}

// holdsFrom reports whether text holds word, in lower case ASCII, in any case, from one of its
// first letter in the case of first. It finds them with strings.IndexByte, which reads a long text
// many times faster than a loop over its bytes.
func holdsFrom(text, word string, first byte) bool {
	for rest := text; ; {
		i := strings.IndexByte(rest, first)
		if i < 0 || len(rest)-i < len(word) {
			return false
		}
		if strings.EqualFold(rest[i:i+len(word)], word) {
			return true
		}
		rest = rest[i+1:]
	}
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

// port is the port of a host, then its path, which follows a colon as a password would.
var port = regexp.MustCompile(`^[0-9]{1,5}/`)

func isLetter(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}

// authorizationPattern finds the name of an Authorization header, or of a proxy, what separates
// it from its value (a colon, an equal sign, the bracket of an index or the comma of a call after
// a quote), and the value, in the brackets of a header of Go printed or not: a word of its scheme,
// if any, then its credentials, a parameter quoted among them (Token token="x").
var authorizationPattern = regexp.MustCompile("(?i)\\b(?:proxy-)?authorization(?:\\\\?[\"'`]\\]?[ \t]*[:=,]|[ \t]*[:=])" +
	"[ \t]*" + quote + "\\[?(?:(?P<scheme>[A-Za-z]+)[ \t]+)?(?P<credentials>[A-Za-z_]+=\"[^\"\\n]*\"|[^\\s\"'`\\\\\\]]+)")

var (
	schemeGroup      = authorizationPattern.SubexpIndex("scheme")
	credentialsGroup = authorizationPattern.SubexpIndex("credentials")
)

// authorized returns where the credentials of the header m are in text, and their family: the
// basic credentials of the basic scheme, a bearer token of any other or of none. A reference, a
// placeholder, the word of a scheme alone or a word of code without a digit is none.
func authorized(text string, m []int) (start, end int, family string, ok bool) {
	start, end = m[2*credentialsGroup], m[2*credentialsGroup+1]
	credentials := strings.TrimRight(text[start:end], ",;)}")
	end = start + len(credentials)
	scheme := ""
	if m[2*schemeGroup] >= 0 {
		scheme = strings.ToLower(text[m[2*schemeGroup]:m[2*schemeGroup+1]])
	}
	if credentials == "" || reference(credentials) || strings.HasPrefix(credentials, "+") ||
		strings.HasPrefix(credentials, "<") || strings.HasPrefix(credentials, "[redacted") {
		return 0, 0, "", false
	}
	if scheme == "" && (schemes[strings.ToLower(credentials)] || identifier.MatchString(credentials) &&
		!strings.ContainsAny(credentials, "0123456789") && len(credentials) < 20) {
		return 0, 0, "", false
	}
	if scheme == "basic" {
		return start, end, "basic credentials", true
	}
	return start, end, "bearer token", true
}

// schemes are the schemes of an Authorization header, which stand alone where code adds the
// credentials after them ("Bearer "+token).
var schemes = map[string]bool{"bearer": true, "basic": true, "token": true, "bot": true, "digest": true, "negotiate": true}

// onlyLetters reports whether s holds letters alone.
func onlyLetters(s string) bool {
	return !strings.ContainsFunc(s, func(c rune) bool { return (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') })
}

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
