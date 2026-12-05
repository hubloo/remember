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

func TestRedactTheShortFlagsOfCommands(t *testing.T) {
	runLeaks(t, []leak{
		{"a password glued to mysql -p", "mysql -u root -phunter2xyz app", "hunter2xyz"},
		{"a quoted password glued to mysqldump -p", `mysqldump -u root -p"hunter2 xyz" app > dump.sql`, "hunter2 xyz"},
		{"the password of docker login", "docker login -u someone -p hunter2xyz registry.example.com", "hunter2xyz"},
		{"the password of sshpass", "sshpass -p hunter2xyz ssh someone@example.com", "hunter2xyz"},
		{"the password of redis-cli", "redis-cli -h cache -a hunter2xyz ping", "hunter2xyz"},
		{"the credentials of httpie", "http -a admin:hunter2xyz https://api.example.com/me", "hunter2xyz"},
		{"a long flag of one dash", "./server -password hunter2xyz -port 8080", "hunter2xyz"},
		{"a user of curl after a quoted url", `curl "https://api.example.com/x?a=1&b=2" -u admin:hunter2xyz`, "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"the prompt of mysql", "mysql -u root -p app", "mysql -u root -p app"},
		{"a port of docker", "docker run -p 8080:80 app", "docker run -p 8080:80 app"},
		{"a variable of sshpass", `sshpass -p "$PASS" ssh host`, `sshpass -p "$PASS" ssh host`},
		{"a user of curl after another command", "true && curl -u someone https://x.example", "true && curl -u someone https://x.example"},
	})
}
