package patterns_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture/patterns"
)

// The fake secrets are built by concatenation, so that no scanner of secrets reads one in the
// sources.
var (
	pemBody = strings.Repeat("A", 64) + "\n" + strings.Repeat("B", 64) + "\n" + strings.Repeat("C", 12) + "=="
	rsaKey  = "-----BEGIN " + "RSA PRIVATE KEY-----\n" + pemBody + "\n-----END " + "RSA PRIVATE KEY-----"
	// firstLine is the first line of a private key, its last line nowhere after it.
	firstLine = "-----BEGIN " + "PRIVATE KEY-----\n"
)

// redacts is a case of the filter: what it reads, and what it gives.
type redacts struct {
	name string
	text string
	want string
}

func runRedacts(t *testing.T, cases []redacts) {
	t.Helper()
	filter := patterns.New()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, filter.Redact(c.text))
		})
	}
}

func TestRedactPrivateKeys(t *testing.T) {
	opensshKey := "-----BEGIN " + "OPENSSH PRIVATE KEY-----\n" + pemBody + "\n-----END " + "OPENSSH PRIVATE KEY-----\n"
	pgpKey := "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\n\n" + pemBody + "\n-----END " + "PGP PRIVATE KEY BLOCK-----"
	encrypted := "-----BEGIN " + "RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0123ABCD\n\n" +
		pemBody + "\n-----END " + "RSA PRIVATE KEY-----"
	escaped := strings.ReplaceAll("-----BEGIN "+"PRIVATE KEY-----\n"+pemBody+"\n-----END "+"PRIVATE KEY-----\n", "\n", `\n`)
	runRedacts(t, []redacts{
		{"an rsa key", "key:\n" + rsaKey + "\ndone", "key:\n[redacted private key]\ndone"},
		{"an openssh key", "$ cat ~/.ssh/id_ed25519\n" + opensshKey, "$ cat ~/.ssh/id_ed25519\n[redacted private key]\n"},
		{"a pgp key", pgpKey, "[redacted private key]"},
		{"an encrypted key with its headers", encrypted, "[redacted private key]"},
		{
			"a key inside a json string", `{"private_key": "` + escaped + `", "client_email": "bot@example.com"}`,
			`{"private_key": "[redacted private key]\n", "client_email": "bot@example.com"}`,
		},
		{"two keys", rsaKey + "\nand\n" + rsaKey, "[redacted private key]\nand\n[redacted private key]"},
		{
			"a key whose end was cut", "-----BEGIN " + "EC PRIVATE KEY-----\n" + pemBody + "\n[... 812 bytes cut ...]\ntail",
			"[redacted private key]\n[... 812 bytes cut ...]\ntail",
		},
		{
			"a key whose end was cut, blanks after its first line",
			"-----BEGIN " + "EC PRIVATE KEY----- \t\n" + pemBody + "\n[... 812 bytes cut ...]\ntail",
			"[redacted private key]\n[... 812 bytes cut ...]\ntail",
		},
		{
			"a text full of first lines without their last", repeated(firstLine),
			strings.Repeat("[redacted private key]\n", quickSize/len(firstLine)),
		},
		{
			"a public key", "-----BEGIN PUBLIC KEY-----\n" + pemBody + "\n-----END PUBLIC KEY-----",
			"-----BEGIN PUBLIC KEY-----\n" + pemBody + "\n-----END PUBLIC KEY-----",
		},
		{
			"a certificate", "-----BEGIN CERTIFICATE-----\n" + pemBody + "\n-----END CERTIFICATE-----",
			"-----BEGIN CERTIFICATE-----\n" + pemBody + "\n-----END CERTIFICATE-----",
		},
	})
}

func TestRedactAWSKeys(t *testing.T) {
	keyID := "AKIA" + strings.Repeat("FAKE", 4)
	sessionKeyID := "ASIA" + strings.Repeat("TEST", 4)
	secret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	runRedacts(t, []redacts{
		{"an access key id", "export AWS_ACCESS_KEY_ID=" + keyID, "export AWS_ACCESS_KEY_ID=[redacted aws access key id]"},
		{"a temporary access key id", `"AccessKeyId": "` + sessionKeyID + `",`, `"AccessKeyId": "[redacted aws access key id]",`},
		{
			"a credentials file",
			"[default]\naws_access_key_id = " + keyID + "\naws_secret_access_key = " + secret + "\nregion = eu-west-3",
			"[default]\naws_access_key_id = [redacted aws access key id]\naws_secret_access_key = [redacted aws secret key]\nregion = eu-west-3",
		},
		{"a variable", "AWS_SECRET_ACCESS_KEY=" + secret + " aws s3 ls", "AWS_SECRET_ACCESS_KEY=[redacted aws secret key] aws s3 ls"},
		{"a json answer", `{"SecretAccessKey": "` + secret + `"}`, `{"SecretAccessKey": "[redacted aws secret key]"}`},
		{"a commit hash", "commit " + strings.Repeat("0a1b2c3d4e", 4), "commit " + strings.Repeat("0a1b2c3d4e", 4)},
		{"an upper case word", "ASIAPACIFIC_REGION", "ASIAPACIFIC_REGION"},
	})
}

func TestRedactGitHubTokens(t *testing.T) {
	classic := "ghp_" + strings.Repeat("a1B2", 9)
	fineGrained := "github_pat_" + strings.Repeat("A", 22) + "_" + strings.Repeat("b", 59)
	runRedacts(t, []redacts{
		{"a token of a person", "GH_TOKEN=" + classic + " gh pr list", "GH_TOKEN=[redacted github token] gh pr list"},
		{"an oauth token", "oauth_token: gho_" + strings.Repeat("x", 36), "oauth_token: [redacted github token]"},
		{"a user to server token", "ghu_" + strings.Repeat("y", 36), "[redacted github token]"},
		{
			"a server to server token in a url", "https://x-access-token:ghs_" + strings.Repeat("z", 36) + "@github.com/cli/cli.git",
			"https://x-access-token:[redacted github token]@github.com/cli/cli.git",
		},
		{"a refresh token", `{"refresh_token":"ghr_` + strings.Repeat("r", 76) + `"}`, `{"refresh_token":"[redacted github token]"}`},
		{"a fine-grained token", "Authorization: token " + fineGrained, "Authorization: token [redacted github token]"},
		{"a word that starts the same", "ghp_short and github_pat_", "ghp_short and github_pat_"},
	})
}

func TestRedactAnthropicKeys(t *testing.T) {
	apiKey := "sk-ant-" + "api03-" + strings.Repeat("Fake_Key-0", 9)
	runRedacts(t, []redacts{
		{"an api key", "ANTHROPIC_API_KEY=" + apiKey, "ANTHROPIC_API_KEY=[redacted anthropic key]"},
		{"an admin key", `"x-api-key": "sk-ant-admin01-` + strings.Repeat("a", 40) + `"`, `"x-api-key": "[redacted anthropic key]"`},
		{"an oauth token", "sk-ant-oat01-" + strings.Repeat("b", 40) + " expires soon", "[redacted anthropic key] expires soon"},
		{"the prefix alone", "keys start with sk-ant-", "keys start with sk-ant-"},
	})
}

func TestRedactOpenAIKeys(t *testing.T) {
	body := strings.Repeat("Fake1Key2", 6)
	runRedacts(t, []redacts{
		{"a key of a project", "OPENAI_API_KEY=sk-proj-" + body + "_" + body, "OPENAI_API_KEY=[redacted openai key]"},
		{"a key of a service account", `api_key="sk-svcacct-` + body + `"`, `api_key="[redacted openai key]"`},
		{"an admin key", "sk-admin-" + body, "[redacted openai key]"},
		{"a key of a user", "client = OpenAI(api_key='sk-" + body + "')", "client = OpenAI(api_key='[redacted openai key]')"},
		{"a name in a style sheet", `<div class="sk-fading-circle-container">`, `<div class="sk-fading-circle-container">`},
		{"a name of a package", "sk-learn-compatible-estimators", "sk-learn-compatible-estimators"},
		{"a word that ends with sk", "task-" + body, "task-" + body},
	})
}

func TestRedactSlackTokens(t *testing.T) {
	runRedacts(t, []redacts{
		{"a bot token", "SLACK_BOT_TOKEN=xoxb-" + "1234567890-1234567890123-" + strings.Repeat("a", 24), "SLACK_BOT_TOKEN=[redacted slack token]"},
		{"a user token", `token: "xoxp-` + strings.Repeat("1", 12) + `-` + strings.Repeat("b", 32) + `"`, `token: "[redacted slack token]"`},
		{"an app token", "xapp-1-" + strings.Repeat("A1", 20) + " connects", "[redacted slack token] connects"},
		{"a rotating token", "xoxe.xoxp-1-" + strings.Repeat("c3", 30) + " rotates", "[redacted slack token] rotates"},
		{"the prefix alone", "tokens start with xoxb-", "tokens start with xoxb-"},
	})
}

func TestRedactStripeLiveKeys(t *testing.T) {
	live := "sk_" + "live_" + strings.Repeat("51Fake", 8)
	restricted := "rk_" + "live_" + strings.Repeat("51Fake", 8)
	publishable := "pk_" + "live_" + strings.Repeat("51Fake", 8)
	runRedacts(t, []redacts{
		{"a secret key", "STRIPE_SECRET_KEY=" + live, "STRIPE_SECRET_KEY=[redacted stripe key]"},
		{"a restricted key", "stripe.api_key = '" + restricted + "'", "stripe.api_key = '[redacted stripe key]'"},
		{"a publishable key", "publishableKey: '" + publishable + "',", "publishableKey: '" + publishable + "',"},
	})
}

func TestRedactGoogleAPIKeys(t *testing.T) {
	key := "AIza" + strings.Repeat("Fa-k_e1", 5)
	runRedacts(t, []redacts{
		{
			"a key in a url", "https://maps.googleapis.com/maps/api/geocode/json?key=" + key + "&address=Paris",
			"https://maps.googleapis.com/maps/api/geocode/json?key=[redacted google api key]&address=Paris",
		},
		{"a key in a configuration", `"apiKey": "` + key + `",`, `"apiKey": "[redacted google api key]",`},
		{"a word that starts the same", "AIzaShort", "AIzaShort"},
	})
}

func TestRedactJSONWebTokens(t *testing.T) {
	// {"alg":"HS256","typ":"JWT"} and {"sub":"fake","name":"Fake"}
	jwt := "eyJ" + "hbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9" + ".eyJ" + "zdWIiOiJmYWtlIiwibmFtZSI6IkZha2UifQ" + "." + strings.Repeat("c2lnbmF0dXJl", 3)
	runRedacts(t, []redacts{
		{"a token in a cookie", "Set-Cookie: session=" + jwt + "; Path=/; HttpOnly", "Set-Cookie: session=[redacted jwt]; Path=/; HttpOnly"},
		{"an unsigned token", "id_token: eyJ" + "hbGciOiJub25lIn0" + ".eyJ" + "zdWIiOiJmYWtlIn0" + ".", "id_token: [redacted jwt]"},
		{"a base64 object alone", "eyJ" + "hbGciOiJub25lIn0", "eyJ" + "hbGciOiJub25lIn0"},
	})
}

func TestRedactAuthorizationHeaders(t *testing.T) {
	token := strings.Repeat("Fake0Token", 3)
	runRedacts(t, []redacts{
		{
			"a bearer token of curl", `curl -H "Authorization: Bearer ` + token + `" https://api.example.com`,
			`curl -H "Authorization: Bearer [redacted bearer token]" https://api.example.com`,
		},
		{
			"a header printed by curl -v", "> authorization: bearer " + token + "\r\n> Accept: */*",
			"> authorization: bearer [redacted bearer token]\r\n> Accept: */*",
		},
		{
			"a header in json", `{"headers": {"Authorization": "Bearer ` + token + `"}}`,
			`{"headers": {"Authorization": "Bearer [redacted bearer token]"}}`,
		},
		{"a token scheme", "Authorization: Token " + token, "Authorization: Token [redacted bearer token]"},
		{"basic credentials", "Proxy-Authorization: Basic ZmFrZTpwYXNzd29yZA==", "Proxy-Authorization: Basic [redacted basic credentials]"},
		{"a header set in code", `req.Header.Set("Authorization", "Bearer "+token)`, `req.Header.Set("Authorization", "Bearer "+token)`},
		{
			"a variable", `curl -H "Authorization: Bearer $GITHUB_TOKEN" https://api.github.com`,
			`curl -H "Authorization: Bearer $GITHUB_TOKEN" https://api.github.com`,
		},
		{"a template", "headers: { Authorization: `Bearer ${token}` },", "headers: { Authorization: `Bearer ${token}` },"},
	})
}

func TestRedactURLCredentials(t *testing.T) {
	runRedacts(t, []redacts{
		{
			"a database", "DATABASE_URL=postgres://app:Fake%40pass1@localhost:5432/app?sslmode=disable",
			"DATABASE_URL=postgres://[redacted url credentials]@localhost:5432/app?sslmode=disable",
		},
		{"a password percent-encoded", "amqp://app:%40Fake1@broker:5672", "amqp://[redacted url credentials]@broker:5672"},
		{
			"a password with an @ left as it is", "mongodb://admin:P@ssw0rd@db:27017/app?authSource=admin",
			"mongodb://[redacted url credentials]@db:27017/app?authSource=admin",
		},
		{"an @ in the path", "https://app:fake-pass@example.com/@someone", "https://[redacted url credentials]@someone"},
		{"a password alone", `redis.from_url("redis://:fakepass@cache:6379/0")`, `redis.from_url("redis://[redacted url credentials]@cache:6379/0")`},
		{
			"a clone over https", "git clone https://someone:fake-password@example.com/team/app.git",
			"git clone https://[redacted url credentials]@example.com/team/app.git",
		},
		{"a user alone", "git clone ssh://git@github.com/cli/cli.git", "git clone ssh://git@github.com/cli/cli.git"},
		{"a remote of git", "git@github.com:cli/cli.git", "git@github.com:cli/cli.git"},
		{"a variable", `url := "postgres://app:${DB_PASSWORD}@db/app"`, `url := "postgres://app:${DB_PASSWORD}@db/app"`},
		{"a variable of the shell", "mysql://root:$MYSQL_PASSWORD@db", "mysql://root:$MYSQL_PASSWORD@db"},
		{
			"a format", `fmt.Sprintf("postgres://%s:%s@%s/%s", user, password, host, name)`,
			`fmt.Sprintf("postgres://%s:%s@%s/%s", user, password, host, name)`,
		},
		{"a template", `f"amqp://{user}:{password}@{host}"`, `f"amqp://{user}:{password}@{host}"`},
		{"a mention in a path", "https://example.com/@someone:status", "https://example.com/@someone:status"},
	})
}

func TestRedactKeepsTextWithoutSecrets(t *testing.T) {
	runRedacts(t, []redacts{
		{"empty", "", ""},
		{"prose", "The tests pass now.", "The tests pass now."},
	})
}

func TestNamesSecretFileFindsADotEnvFile(t *testing.T) {
	filter := patterns.New()
	for _, input := range []string{
		`{"file_path":"/home/dev/app/.env"}`,
		`{"command":"cat .env"}`,
		"cat .env.local | grep API",
		"source .env && npm start",
		`{"pattern":"TOKEN","path":".env.production"}`,
		"diff .env.example .env",
		`{"file_path":"C:\\app\\.env"}`,
		"docker run --env-file=.env app",
		`{"file_path":"/app/.env","content":"API_KEY=x"}`,
		`{"file_path":"/app/.env.local","old_string":"a","new_string":"b"}`,
		`{"pattern":"API_KEY","glob":".env*"}`,
		`{"pattern":"API_KEY","glob":"**/.env.*"}`,
		`{"pattern":"API_KEY","glob":".env.{local,prod}"}`,
		`{"pattern":"API_KEY","glob":"{.env,.env.local}"}`,
		"cat .env*.local",
		"ls -la .env.[a-z]*",
	} {
		assert.True(t, filter.NamesSecretFile(input), input)
	}
}

func TestNamesSecretFileKeepsOtherFiles(t *testing.T) {
	filter := patterns.New()
	for _, input := range []string{
		`{"file_path":"/home/dev/app/config.ts"}`,
		"grep -rn process.env.API_URL src/",
		"const key = import.meta.env.VITE_KEY",
		".env/bin/python -m pip install requests",
		"cat .environment",
		"grep -rn process.env src/",
		"cat ~/.ssh/id_ed25519.pub",
		"cat ~/.ssh/known_hosts",
		"kubectl get pods",
		"kubectl describe secret db",
		"aws ssm get-parameter --name /app/region",
		"vault status",
		`{"pattern":"id_token"}`,
		`{"pattern":"API_KEY","glob":"*.ts"}`,
		"ls -la",
		"",
	} {
		assert.False(t, filter.NamesSecretFile(input), input)
	}
}

func TestRedactNPMTokens(t *testing.T) {
	token := "npm_" + strings.Repeat("Fak3", 9)
	runRedacts(t, []redacts{
		{"a token in an .npmrc", "//registry.npmjs.org/:_authToken=" + token, "//registry.npmjs.org/:_authToken=[redacted npm token]"},
		{"a token in a variable", "NPM_TOKEN=" + token + " npm publish", "NPM_TOKEN=[redacted npm token] npm publish"},
		{"a setting of npm", "npm_config_registry=https://registry.npmjs.org/", "npm_config_registry=https://registry.npmjs.org/"},
	})
}

func TestRedactGitLabTokens(t *testing.T) {
	token := "glpat-" + strings.Repeat("F4ke", 5)
	runRedacts(t, []redacts{
		{
			"a token in a header", `curl -H "PRIVATE-TOKEN: ` + token + `" https://gitlab.com/api/v4/projects`,
			`curl -H "PRIVATE-TOKEN: [redacted gitlab token]" https://gitlab.com/api/v4/projects`,
		},
		{"a runner token", "token = \"glrt-" + strings.Repeat("R0nner", 4) + "\"", "token = \"[redacted gitlab token]\""},
		{"the prefix alone", "tokens start with glpat-", "tokens start with glpat-"},
	})
}

func TestRedactHuggingFaceTokens(t *testing.T) {
	token := "hf_" + strings.Repeat("FakeHug", 5)
	runRedacts(t, []redacts{
		{"a token in a variable", "HF_TOKEN=" + token + " python train.py", "HF_TOKEN=[redacted hugging face token] python train.py"},
		{"a token in code", `login(token="` + token + `")`, `login(token="[redacted hugging face token]")`},
		{"a name of a function", "from huggingface_hub import hf_hub_download", "from huggingface_hub import hf_hub_download"},
		{"a long name in lower case", "hf_" + strings.Repeat("transformers", 3), "hf_" + strings.Repeat("transformers", 3)},
	})
}

func TestRedactWebhookSecrets(t *testing.T) {
	secret := "whsec_" + strings.Repeat("F4keS1gn", 4)
	runRedacts(t, []redacts{
		{"a secret in a variable", "STRIPE_WEBHOOK_SECRET=" + secret, "STRIPE_WEBHOOK_SECRET=[redacted webhook secret]"},
		{
			"a secret printed by the stripe command", "Your webhook signing secret is " + secret + " (^C to quit)",
			"Your webhook signing secret is [redacted webhook secret] (^C to quit)",
		},
		{"the prefix alone", "secrets start with whsec_", "secrets start with whsec_"},
	})
}

func TestRedactGoogleOAuthSecrets(t *testing.T) {
	secret := "GOCSPX-" + strings.Repeat("F4ke-", 5) + "abc"
	runRedacts(t, []redacts{
		{
			"a client secret file", `{"installed":{"client_secret":"` + secret + `"}}`,
			`{"installed":{"client_secret":"[redacted google oauth secret]"}}`,
		},
		{"a secret in a flag", "--oauth-client-secret=" + secret, "--oauth-client-secret=[redacted google oauth secret]"},
		{"the prefix alone", "secrets start with GOCSPX-", "secrets start with GOCSPX-"},
	})
}

func TestRedactWebhookURLs(t *testing.T) {
	slack := "https://hooks.slack.com/services/T0FAKE000/B0FAKE000/" + strings.Repeat("F4ke", 6)
	discord := "https://discord.com/api/webhooks/123456789012345678/" + strings.Repeat("F4ke-Hook_", 6)
	runRedacts(t, []redacts{
		{
			"a slack webhook", `curl -X POST -d '{"text":"done"}' ` + slack,
			`curl -X POST -d '{"text":"done"}' [redacted slack webhook]`,
		},
		{"a slack webhook in a variable", "SLACK_WEBHOOK_URL=" + slack, "SLACK_WEBHOOK_URL=[redacted slack webhook]"},
		{"a discord webhook", `webhook_url: "` + discord + `"`, `webhook_url: "[redacted discord webhook]"`},
		{"the documentation of slack", "see https://api.slack.com/messaging/webhooks", "see https://api.slack.com/messaging/webhooks"},
	})
}

func TestRedactJSONEncodedText(t *testing.T) {
	secret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	token := strings.Repeat("Fake0Token", 3)
	runRedacts(t, []redacts{
		{"an object in a string", `"{\"user\": \"app\", \"password\": \"hunter\"}"`, `"{\"user\": \"app\", \"password\": \"[redacted password]\"}"`},
		{
			"a command in a string", `{"command":"export API_TOKEN=\"f4k3\" && ./deploy.sh"}`,
			`{"command":"export API_TOKEN=\"[redacted token]\" && ./deploy.sh"}`,
		},
		{"an aws answer in a string", `"{\"SecretAccessKey\": \"` + secret + `\"}"`, `"{\"SecretAccessKey\": \"[redacted aws secret key]\"}"`},
		{
			"a header in a string", `"{\"Authorization\": \"Bearer ` + token + `\"}"`,
			`"{\"Authorization\": \"Bearer [redacted bearer token]\"}"`,
		},
		{
			"yaml in a string", `{"content":"database:\n  user: app\n  password: hunter\n"}`,
			`{"content":"database:\n  user: app\n  password: [redacted password]\n"}`,
		},
		{
			"an environment file in a string", `{"content":"DB_PASSWORD=xK9&mP2q\ntoken: f4k3\nDEBUG=1\n"}`,
			`{"content":"DB_PASSWORD=[redacted password]\ntoken: [redacted token]\nDEBUG=1\n"}`,
		},
		{"a type in a string", `{"content":"type User = {\n  password: string\n}"}`, `{"content":"type User = {\n  password: string\n}"}`},
		{"no value in a string", `"{\"password\": \"\", \"token\": null}"`, `"{\"password\": \"\", \"token\": null}"`},
	})
}

// leak is a text a review found the filter leaked a secret of: whatever else it gives, the filter
// keeps no half of the secret.
type leak struct {
	name   string
	text   string
	secret string
}

func runLeaks(t *testing.T, leaks []leak) {
	t.Helper()
	filter := patterns.New()
	for _, l := range leaks {
		t.Run(l.name, func(t *testing.T) {
			redacted := filter.Redact(l.text)

			assert.Contains(t, redacted, "[redacted ")
			assert.NotContains(t, redacted, l.secret[:len(l.secret)/2])
			assert.NotContains(t, redacted, l.secret[len(l.secret)/2:])
		})
	}
}

func TestRedactPrivateKeysCutIndentedOrEncoded(t *testing.T) {
	begin, end := "-----BEGIN "+"RSA PRIVATE KEY-----", "-----END "+"RSA PRIVATE KEY-----"
	first, second, last := strings.Repeat("Mk3y", 16), strings.Repeat("Bod7", 16), strings.Repeat("T4il", 8)+"=="
	runLeaks(t, []leak{
		{"a lone escaped newline", `{"private_key": "` + begin + `\n` + first + `\n` + second, second},
		{"an indented key cut", "tls:\n  key: |\n    " + begin + "\n    " + first + "\n    " + second + "\n", second},
		{"the numbered lines of cat -n", "     1\t" + begin + "\n     2\t" + first + "\n     3\t" + second + "\n", second},
		{"the numbered lines of a read", "     1\u2192" + begin + "\n     2\u2192" + first + "\n     3\u2192" + second, second},
		{"the lines of a search", "key.pem:1:" + begin + "\nkey.pem:2:" + first + "\nkey.pem:3:" + second, second},
		{"the tail of a key", "$ tail -n 3 key.pem\n" + first + "\n" + last + "\n" + end + "\n", first},
		{"the end of a key read from an offset", "    27\u2192" + second + "\n    28\u2192" + last + "\n    29\u2192" + end, last},
		{"a key whose start was cut", "[... 812 bytes cut ...]\n" + second + "\n" + last + "\n" + end, second},
		{"the end of a key inside a json string", `{"private_key": "` + first + `\n` + last + `\n` + end + `\n"}`, first},
		{"a key in base64", "users:\n- name: admin\n  user:\n    client-key-data: " + base64.StdEncoding.EncodeToString([]byte(rsaKey)), base64.StdEncoding.EncodeToString([]byte(rsaKey))},
		{
			"the end of a key in the source of a notebook",
			"   \"source\": [\n    \"" + first + "\\n\",\n    \"" + last + "\\n\",\n    \"" + end + "\\n\"\n   ]", first,
		},
		{"the end of a key in a list of lines", `"source": ["` + first + `\n", "` + last + `\n", "` + end + `\n"]`, first},
	})
	runRedacts(t, []redacts{
		{
			"the lines before the tail of a key", "notes\n" + first + "\n" + end + "\ndone",
			"notes\n[redacted private key]\ndone",
		},
		{"an end alone", end, end},
	})
}

// armoredKey returns the 20 lines of a private key of PGP in ASCII armor: its first line, a header
// of the version of gpg, a blank line, 15 lines of base64, its checksum and its last line.
func armoredKey() []string {
	lines := []string{"-----BEGIN " + "PGP PRIVATE KEY BLOCK-----", "Version: GnuPG v1", ""}
	for i := range 15 {
		lines = append(lines, strings.Repeat(fmt.Sprintf("%02dPgpK3yL1ne", i), 6)[:64])
	}
	return append(lines, "=Xy7q", "-----END "+"PGP PRIVATE KEY BLOCK-----")
}

func TestRedactArmoredKeysCut(t *testing.T) {
	key := armoredKey()
	tail := "$ tail -n 18 key.asc\n" + strings.Join(key[2:], "\n") + "\n"
	head := "$ head -n 15 key.asc\n" + strings.Join(key[:15], "\n") + "\n"
	runLeaks(t, []leak{
		{"the first line of base64 of a tail", tail, key[3]},
		{"the last line of base64 of a tail", tail, key[17]},
		{"the checksum of a tail", tail, key[18]},
		{"the first line of base64 of a head", head, key[3]},
		{"the last line of base64 of a head", head, key[14]},
	})
}

func TestRedactKeysCutWhoseLastLineIsShort(t *testing.T) {
	end := "-----END " + "RSA PRIVATE KEY-----"
	first, second := strings.Repeat("Mk3y", 16), strings.Repeat("Bod7", 16)
	key := armoredKey()
	var cases []redacts
	for _, short := range []string{"Zq9W", "Zq9WvX4u", "Zq9WvX4uR2tP"} {
		cases = append(cases,
			redacts{
				fmt.Sprintf("a tail ended by %d characters", len(short)),
				"$ tail -n 4 key.pem\n" + first + "\n" + second + "\n" + short + "\n" + end + "\n",
				"$ tail -n 4 key.pem\n[redacted private key]\n",
			},
			redacts{
				fmt.Sprintf("an armor ended by %d characters", len(short)),
				"$ tail -n 6 key.asc\n" + strings.Join(key[14:17], "\n") + "\n" + short + "\n" + key[18] + "\n" + key[19] + "\n",
				"$ tail -n 6 key.asc\n[redacted private key]\n",
			},
		)
	}
	runRedacts(t, append(cases,
		redacts{"a word before an end alone", "done\n" + end, "done\n" + end},
		redacts{"a word and a blank line before an end alone", "notes\n\ndone\n" + end, "notes\n\ndone\n" + end},
	))
}

func TestRedactAKeyInBase64OverLines(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte(rsaKey))
	wrap := func(width int) []string {
		var lines []string
		for i := 0; i < len(encoded); i += width {
			lines = append(lines, encoded[i:min(i+width, len(encoded))])
		}
		return lines
	}
	gnu, openssl := wrap(76), wrap(64)
	numbered := func(lines []string, number func(i int) string) string {
		var b strings.Builder
		for i, line := range lines {
			b.WriteString(number(i+1) + line + "\n")
		}
		return b.String()
	}
	catN := numbered(gnu, func(i int) string { return fmt.Sprintf("%6d\t", i) })
	read := numbered(gnu, func(i int) string { return fmt.Sprintf("%6d\u2192", i) })
	indented := numbered(gnu, func(int) string { return "    " })
	runLeaks(t, []leak{
		{"the second line of gnu base64", "$ base64 key.pem\n" + strings.Join(gnu, "\n") + "\n", gnu[1]},
		{"the last line of gnu base64", "$ base64 key.pem\n" + strings.Join(gnu, "\n") + "\n", gnu[len(gnu)-1]},
		{"the second line of openssl base64", "$ openssl base64 -in key.pem\n" + strings.Join(openssl, "\r\n") + "\r\n", openssl[1]},
		{"the second line of base64 numbered by cat -n", "$ base64 key.pem | cat -n\n" + catN, gnu[1]},
		{"the third line of base64 numbered by a read", read, gnu[2]},
		{"the second line of indented base64", "data:\n  tls.key: |\n" + indented, gnu[1]},
	})
}

func TestLinesOfKeysAreQuick(t *testing.T) {
	line, end := strings.Repeat("A", 64), "-----END "+"RSA PRIVATE KEY-----"
	runQuick(t, []quick{
		{"short lines before last lines", repeated("Zq9W\n" + end + "\n")},
		{"short lines before one last line", repeated("Zq9W\n") + end},
		{"keys ended by a short line", repeated(line + "\nZq9W\n" + end + "\n")},
		{"one key of numbered lines in base64", "LS0tLS1CRUdJTi" + line + "\n" + repeated("     1\t"+line+"\n")},
		{"first lines in base64 before numbers", repeated("LS0tLS1CRUdJTi" + line[:16] + "\n     1\t")},
	})
}

func TestRedactAuthorizationsOfAnyScheme(t *testing.T) {
	token := strings.Repeat("Fake0Token", 3)
	bot := "MTIzNDU2Nzg5MDEy" + ".GaBcDe." + strings.Repeat("b0tS1gn", 4)
	runLeaks(t, []leak{
		{"no scheme", "Authorization: lin_api_" + token, token},
		{"the scheme of a bot", "Authorization: Bot " + bot, bot},
		{"a token of sanctum", "Authorization: Bearer 3|" + token, token},
		{"a header set in an index", `headers["Authorization"] = "Bearer ` + token + `"`, token},
		{"a header set by a call", `req.Header.Set("Authorization", "Bearer ` + token + `")`, token},
		{"a bearer token anywhere", "token_type=Bearer; Bearer " + token, token},
		{"a bearer token under another header", `-H 'X-Upstream-Auth: Bearer ` + token + `'`, token},
	})
	runRedacts(t, []redacts{
		{"a variable without a scheme", "headers: { Authorization: authHeader },", "headers: { Authorization: authHeader },"},
		{"prose", "Send a Bearer token in the header.", "Send a Bearer token in the header."},
		{"a bearer of a variable", `"Bearer " + token`, `"Bearer " + token`},
		{"a bearer redacted already", "Bearer [redacted bearer token]", "Bearer [redacted bearer token]"},
	})
}

func TestRedactURLCredentialsWithDelimiters(t *testing.T) {
	pat := strings.Repeat("p4t0", 13)
	runLeaks(t, []leak{
		{"a number sign", "postgresql://app:Pa#ss1word@db/app", "Pa#ss1word"},
		{"a question mark", "redis://:abc?def123@cache:6379/0", "abc?def123"},
		{"a slash", "postgres://app:ab/cd123@db:5432/app", "ab/cd123"},
		{"a token in place of a user", "git clone https://" + pat + "@dev.azure.com/org/project/_git/repo", pat},
		{"a data source of go mysql", `dsn := "app:Xy7pass99@tcp(db:3306)/app?parseTime=true"`, "Xy7pass99"},
		{"a socket of go mysql", `"root:Xy7pass99@unix(/tmp/mysql.sock)/app"`, "Xy7pass99"},
		{"a password of digits", "postgres://app:73519@db/app", "73519"},
	})
	runRedacts(t, []redacts{
		{"a port then an @ in the path", "https://example.com:8080/users/@me", "https://example.com:8080/users/@me"},
		{"a port then an @ in the query", "http://localhost:3000/invite?email=a@example.com", "http://localhost:3000/invite?email=a@example.com"},
		{"a user that is a word", "https://someone@example.com/app.git", "https://someone@example.com/app.git"},
	})
}

func TestNamesSecretFileFindsOtherSecretFilesAndCommands(t *testing.T) {
	filter := patterns.New()
	for _, input := range []string{
		"cat ~/.netrc",
		`{"file_path":"C:\\Users\\someone\\_netrc"}`,
		"cat ~/.pgpass",
		"cat ~/.git-credentials",
		`{"file_path":"/home/someone/.aws/credentials"}`,
		"cat ~/.docker/config.json",
		`{"file_path":"/home/someone/.kube/config"}`,
		"cat ~/.ssh/id_rsa",
		`{"file_path":"/home/someone/.ssh/id_github"}`,
		"cat id_ed25519",
		"openssl rsa -in server.key -text",
		`{"file_path":"/etc/ssl/private/site.pem"}`,
		"cat cert.p12 | base64",
		"cat cert.pfx",
		"cat putty.ppk",
		"cat terraform.tfstate",
		"cat terraform.tfstate.backup",
		`{"file_path":"/app/config/master.key"}`,
		`{"file_path":"/home/someone/Downloads/client_secret_1234.apps.googleusercontent.com.json"}`,
		"cat .envrc",
		"cat app.env",
		"cat .env-production",
		"cat .env_local",
		"kubectl get secret db -o yaml",
		"kubectl -n prod get secrets -o json",
		"aws secretsmanager get-secret-value --secret-id prod/db",
		"aws ssm get-parameter --name /app/db --with-decryption",
		"aws ssm get-parameters-by-path --path /app --with-decryption",
		"gcloud secrets versions access latest --secret=db",
		"gcloud auth print-access-token",
		"gcloud auth application-default print-access-token",
		"gcloud auth print-identity-token",
		"vault kv get secret/app",
		"vault read database/creds/app",
		"vault login -method=userpass username=someone",
		"vault token create -policy=app",
		"op read op://vault/item/password",
		"op item get db --fields password",
		"security find-generic-password -s app -w",
		"security find-internet-password -s example.com -w",
		"az storage account keys list -n account",
		"az cognitiveservices account keys list --name app",
	} {
		assert.True(t, filter.NamesSecretFile(input), input)
	}
}

func TestRedactTheTokensOfMoreProviders(t *testing.T) {
	body := strings.Repeat("F4keT0ken", 4)
	hex := strings.Repeat("0f1e2d3c", 8)
	awsSecret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	for _, l := range []leak{
		{"a google oauth token", "access_token: ya29" + "." + body, body},
		{"a vault service token", "export VAULT_TOKEN=" + "hvs" + "." + body, body},
		{"a vault batch token", "hvb" + "." + body, body},
		{"a vault recovery token", "hvr" + "." + body, body},
		{"a sendgrid key", "SG" + "." + strings.Repeat("F4keS3nd", 3) + "." + body, body},
		{"a pypi token", "password = " + "pypi-" + "AgE" + body, body},
		{"a docker token", "docker login -u someone --password-stdin <<< " + "dckr_" + "pat_" + body, body},
		{"a slack client token", "xoxc" + "-" + "1234567890-" + body, body},
		{"a slack cookie token", "d=" + "xoxd" + "-" + body + "%2F" + body, body},
		{"a digitalocean token", "doctl auth init -t " + "dop_" + "v1_" + hex, hex},
		{"a digitalocean oauth token", "doo_" + "v1_" + hex, hex},
		{"a shopify token", "X-Shopify-Access-Token: " + "shpat" + "_" + hex[:32], hex[:32]},
		{"a shopify shared secret", "shpss" + "_" + hex[:32], hex[:32]},
		{"a linear key", "LINEAR=" + "lin_" + "api_" + body, body},
		{"an age key", "AGE-SECRET-" + "KEY-1" + strings.ToUpper(body), strings.ToUpper(body)},
		{"a postman key", "PMAK" + "-" + body + "-" + body, body},
		{"an atlassian token", "ATATT" + "3x" + body, body},
		{"a bitbucket app password", "ATBB" + body, body},
		{"a sentry user token", "sntry" + "u_" + body, body},
		{"a sentry organization token", "sntry" + "s_" + body, body},
		{"a grafana service account token", "glsa" + "_" + body + "_0f1e2d3c", body},
		{"a grafana cloud token", "glc" + "_" + body, body},
		{"a tailscale key", "tailscale up --authkey " + "tskey" + "-auth-" + body, body},
		{"a databricks token", "DATABRICKS=" + "dapi" + hex[:32], hex[:32]},
		{"a gitlab trigger token", "glptt" + "-" + body, body},
		{"a gitlab job token", "glcbt" + "-64_" + body, body},
		{"a gitlab sso token", "glsoat" + "-" + body, body},
		{"a gitlab oauth secret", "gloas" + "-" + hex, hex},
		{"an aws secret next to its id", "Access key ID,Secret access key\n" + "AKIA" + "FAKEFAKEFAKEFAKE," + awsSecret + "\n", awsSecret},
		{"the signature of an azure url", "https://acct.blob.core.windows.net/c/b?sv=2024-01-01&se=2026&sig=" + body + "%3D", body},
		{"the signature of an s3 url", "https://b.s3.amazonaws.com/k?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=" + hex, hex},
		{"the session token of an s3 url", "https://b.s3.amazonaws.com/k?X-Amz-Security-Token=" + body + "&X-Amz-Date=1", body},
		{"the signature of a gcs url", "https://storage.googleapis.com/b/o?X-Goog-Algorithm=GOOG4&X-Goog-Signature=" + hex, hex},
	} {
		runLeaks(t, []leak{l})
	}
}

func TestRedactAURLSignatureRedactedAlreadyOnce(t *testing.T) {
	url := "https://b.s3.amazonaws.com/k?X-Amz-Signature=[redacted url signature]&X-Amz-Date=1"
	runRedacts(t, []redacts{
		{"a signature redacted already", url, url},
		{"a signature of another family", "https://h/b?sig=[redacted jwt]", "https://h/b?sig=[redacted jwt]"},
	})
}

func TestRedactPairingCodes(t *testing.T) {
	code := "remember1:" + strings.Repeat("Fak3-c0de_", 8)
	runRedacts(t, []redacts{
		{"a code joined with", "remember join " + code, "remember join [redacted pairing code]"},
		{"a code in a sentence", "the code is " + code + ", within 10 minutes", "the code is [redacted pairing code], within 10 minutes"},
		{"the prefix alone", "a code starts with remember1: and its body", "a code starts with remember1: and its body"},
	})
}

func TestNamesSecretFileFindsMoreCommandsThatPrintSecrets(t *testing.T) {
	filter := patterns.New()
	for _, input := range []string{
		"az keyvault secret show --vault-name app --name db",
		"az keyvault secret download --vault-name app --name db --file db.txt",
		"terraform output -json",
		"terraform output -raw db_password",
		"terraform -chdir=infra output -json",
		"aws configure get aws_secret_access_key",
		"aws configure get default.aws_session_token",
		"aws ecr get-login-password --region eu-west-3 | docker login -u AWS --password-stdin x",
		"aws secretsmanager batch-get-secret-value --secret-id-list a b",
		"fly auth token",
		"flyctl auth token",
		"pass show email/work",
		"bw get password github",
		"doppler secrets get DB_PASSWORD --plain",
		"doppler secrets download --no-file",
		"sops -d secrets.enc.yaml",
		"sops --decrypt secrets.enc.yaml",
		"sops decrypt secrets.enc.yaml",
		"heroku auth:token",
		"openssl rand -hex 32",
		"wg genkey",
		"kubectl get -n prod secret db -o yaml",
		"kubectl -n prod get secret/db -o jsonpath='{.data}'",
		"kubectl get secrets,configmaps -A",
		"oc get secrets -n app",
		`{"command":"kubectl get --namespace prod secrets"}`,
		"echo $(kubectl get secrets)",
		"kubectl get secret|jq .data",
		"kubectl get secret; echo done",
		"kubectl get Secret db -o yaml",
		"kubectl get cm,secret -n app -o yaml | base64 -d",
		"kubectl get configmap/app,secret/db -o yaml",
		"k get secret db -o yaml",
	} {
		assert.True(t, filter.NamesSecretFile(input), input)
	}
	for _, input := range []string{
		"kubectl get pods -n prod",
		"kubectl get configmap secret-config",
		"kubectl get secretstores",
		"k get pods",
		"terraform output",
		"aws configure get region",
		"pass --help",
	} {
		assert.False(t, filter.NamesSecretFile(input), input)
	}
}

func TestRedactAuthorizationsThatWrapTheirCredentials(t *testing.T) {
	token := strings.Repeat("Fake0Token", 3)
	runLeaks(t, []leak{
		{"a header of go printed", "map[Accept:[*/*] Authorization:[Bearer " + token + "]]", token},
		{"a header of go without a scheme", "map[Authorization:[" + token + "]]", token},
		{"a token of rails", `Authorization: Token token="` + token + `"`, token},
		{"a token of rails and its email", `Authorization: Token token="` + token + `", email="someone@example.com"`, token},
	})
}

func TestRedactTheTokensOfTelegramAndTheWebhooksOfTeams(t *testing.T) {
	telegram := "123456789" + ":" + "AAH" + strings.Repeat("Fake_t0k3n-", 3)
	guid := "0f8fad5b-d9cb-469f-a165-70867728950e"
	teams := "https://example.webhook.office.com/webhookb2/" + guid + "@" + guid + "/IncomingWebhook/" +
		strings.Repeat("f4ke", 8) + "/" + guid
	runLeaks(t, []leak{
		{"a bot of telegram", "curl https://api.telegram.org/bot" + telegram + "/sendMessage -d chat_id=1", telegram},
		{"a webhook of teams", "TEAMS_URL=" + teams, teams},
		{"a webhook of teams in a call", `requests.post("` + teams + `", json=card)`, teams},
	})
}

func TestRedactTheSecretsOfTheOutputsOfAWS(t *testing.T) {
	awsID := "AKIA" + strings.Repeat("FAKE", 4)
	awsSecret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	session := "ASIA" + strings.Repeat("TEMP", 4)
	runLeaks(t, []leak{
		{"text", "ACCESSKEY\t" + awsID + "\t2026-12-05T10:00:00+00:00\t" + awsSecret + "\tActive\tdeploy", awsSecret},
		{"a table", "|  " + awsID + " |  2026-12-05T10:00:00+00:00  |  " + awsSecret + "  |  Active  |  deploy  |", awsSecret},
		{"credentials of sts", "CREDENTIALS\t" + session + "\t2026-12-05T11:00:00+00:00\t" + awsSecret + "\tFwoGZXIvYXdzEFake", awsSecret},
		{"a secure string", `{"Parameter": {"Name": "/app/db", "Type": "SecureString", "Value": "hunter2xyz", "Version": 3}}`, "hunter2xyz"},
		{"a secure string before its type", `{"Name": "/app/db", "Value": "hunter2xyz", "Type": "SecureString"}`, "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{
			"a commit beside a key id", awsID + " added in 3f2a9c1e5b7d4a6f8e0c2b4d6f8a0c2e4b6d8f0a",
			"[redacted aws access key id] added in 3f2a9c1e5b7d4a6f8e0c2b4d6f8a0c2e4b6d8f0a",
		},
		{
			"a string parameter", `{"Name": "/app/region", "Type": "String", "Value": "eu-west-3"}`,
			`{"Name": "/app/region", "Type": "String", "Value": "eu-west-3"}`,
		},
		{
			"a zone of asia", "TZ=Asia/Tokyo " + strings.Repeat("abcdefghij", 4),
			"TZ=Asia/Tokyo " + strings.Repeat("abcdefghij", 4),
		},
		{"an id of another case", "asia0123456789abcdef " + strings.Repeat("abcdefghij", 4), "asia0123456789abcdef " + strings.Repeat("abcdefghij", 4)},
	})
}

func TestRedactReadsTheTextBehindColourCodes(t *testing.T) {
	runLeaks(t, []leak{
		{"a search of rg", "\x1b[35mconfig/app.yml\x1b[0m:\x1b[32m7\x1b[0m:    password: xK9&mP2q", "xK9&mP2q"},
		{"a name in bold", "\x1b[1mDB_PASSWORD\x1b[0m=hunter2xyz", "hunter2xyz"},
		{"a link of a terminal", "\x1b]8;;file:///app/.env\x1b\\DB_PASSWORD\x1b]8;;\x1b\\=hunter2xyz", "hunter2xyz"},
		{"the reset of tput", "\x1b[1mDB_PASSWORD\x1b(B\x1b[m=hunter2xyz", "hunter2xyz"},
		{"the highlight of grep inside a name", "DB_\x1b[01;31m\x1b[KPASS\x1b[m\x1b[KWORD=hunter2xyz", "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"a value in red", "\x1b[31mpassword: xK9&mP2q\x1b[0m", "password: [redacted password]"},
		{"colours without a secret", "\x1b[32mok\x1b[0m  example.com/app", "ok  example.com/app"},
		{"a lone escape before a blank", "password\x1b hunter2xyz", "password [redacted password]"},
		{"the reset of tput inside a value", "DB_PASSWORD=Hunt\x1b(B3r!x", "DB_PASSWORD=[redacted password]"},
		{"a move of a line inside a value", "DB_PASSWORD=Hunt\x1bM3r!x", "DB_PASSWORD=[redacted password]"},
		{"a saved cursor inside a value", "DB_PASSWORD=Hunt\x1b73r!x", "DB_PASSWORD=[redacted password]"},
		{"the letter after a lone escape", "\x1bQuiet mode", "Quiet mode"},
	})
}
