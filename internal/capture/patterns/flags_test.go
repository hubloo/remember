package patterns_test

import (
	"strings"
	"testing"
)

func TestRedactFlagsOfACommandLine(t *testing.T) {
	secret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	runRedacts(t, []redacts{
		{"a password", "mysql -u root --password hunter2 app", "mysql -u root --password [redacted password] app"},
		{"a token", "vault login --token f4k3-t0ken", "vault login --token [redacted token]"},
		{"a quoted secret", "app --client-secret 's3cr3t value' --verbose", "app --client-secret '[redacted secret]' --verbose"},
		{"a value with symbols", "app --password xK9&mP2q --dry-run", "app --password [redacted password] --dry-run"},
		{"an escaped value", `{"command":"app --token \"f4k3\""}`, `{"command":"app --token \"[redacted token]\""}`},
		{"an opaque key", "app --key " + strings.Repeat("f4k3", 5), "app --key [redacted key]"},
		{
			"a secret key of aws", "aws configure set aws_secret_access_key " + secret,
			"aws configure set aws_secret_access_key [redacted aws secret key]",
		},
		{
			"a session token of aws", "aws configure set profile.dev.aws_session_token F4keSession",
			"aws configure set profile.dev.aws_session_token [redacted token]",
		},
		{"a user of curl", "curl -u admin:hunter2 https://api.example.com", "curl -u admin:[redacted password] https://api.example.com"},
		{"a quoted user of curl", `curl --user "admin:hunter2" https://x.example`, `curl --user "admin:[redacted password]" https://x.example`},
		{"a user of curl on another line", "curl -s \\\n  -uadmin:hunter2 https://x.example", "curl -s \\\n  -uadmin:[redacted password] https://x.example"},
	})
}

func TestRedactKeepsFlagsThatHoldNoSecret(t *testing.T) {
	keeps := []string{
		"psql --no-password -h db",
		"docker login --password-stdin < token.txt",
		"gh auth login --with-token < token.txt",
		"app --token-file ./token --secret-name db",
		"app --token $API_TOKEN --password \"$DB_PASSWORD\"",
		"Pass --token or --password to sign in.",
		"app --token <token>",
		"app --key path/to/key.pem",
		"app --password false",
		"aws configure set default.region eu-west-3",
		"docker run -u 1000:1000 app",
		"git push -u origin main",
		"curl -u $USER:$PASSWORD https://x.example",
		"curl -u someone https://x.example",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}
