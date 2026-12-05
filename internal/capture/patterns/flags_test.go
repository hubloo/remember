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
		{"a value that starts with a dash", "app --password -Xy9secret --verbose", "app --password [redacted password] --verbose"},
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

func TestRedactThePasswordFlagsOfMoreCommands(t *testing.T) {
	runLeaks(t, []leak{
		{"sqlcmd", "sqlcmd -S db -U sa -P 'Str0ng!Pass' -Q 'SELECT 1'", "Str0ng!Pass"},
		{"the login of azure", "az login -u admin@example.com -p hunter2xyz", "hunter2xyz"},
		{"the login of openshift", "oc login -u admin -p hunter2xyz https://api.example.com:6443", "hunter2xyz"},
		{"the login of cloud foundry", "cf login -a api.example.com -u admin -p hunter2xyz", "hunter2xyz"},
		{"twine", "twine upload -u someone -p tw1ne-fake-pass dist/*", "tw1ne-fake-pass"},
		{"mongosh", `mongosh "mongodb://db:27017" -u admin -p hunter2xyz`, "hunter2xyz"},
		{"mongodump", "mongodump -u admin -p hunter2xyz --db app", "hunter2xyz"},
		{"ldapsearch", "ldapsearch -x -D cn=admin,dc=example,dc=com -w hunter2xyz -b dc=example,dc=com", "hunter2xyz"},
		{"htpasswd to a file", "htpasswd -b .htpasswd admin hunter2xyz", "hunter2xyz"},
		{"htpasswd creating a file", "htpasswd -bc /etc/nginx/.htpasswd admin hunter2xyz", "hunter2xyz"},
		{"htpasswd to the output", "htpasswd -nb admin hunter2xyz", "hunter2xyz"},
		{"smbclient", "smbclient //server/share -U admin%hunter2xyz", "hunter2xyz"},
		{"zip", "zip -P hunter2xyz secret.zip notes.txt", "hunter2xyz"},
		{"7z", "7z a -phunter2xyz archive.7z dir", "hunter2xyz"},
		{"ssh-keygen", "ssh-keygen -t ed25519 -N 'hunter2xyz' -f key", "hunter2xyz"},
		{"the proxy user of curl", "curl --proxy-user admin:hunter2xyz https://x.example", "hunter2xyz"},
		{"the proxy user of curl in short", "curl -U admin:hunter2xyz -x proxy:8080 https://x.example", "hunter2xyz"},
		{"a password piped to sudo", "echo hunter2xyz | sudo -S apt update", "hunter2xyz"},
		{"a password piped to docker", "echo 'hunter2xyz' | docker login -u me --password-stdin registry.example.com", "hunter2xyz"},
		{"the second flag of ssh-keygen", "ssh-keygen -p -f key -P 0ld-fake-pass -N n3w-fake-pass", "0ld-fake-pass"},
		{"the last flag of ssh-keygen", "ssh-keygen -p -f key -P 0ld-fake-pass -N n3w-fake-pass", "n3w-fake-pass"},
		{"a password that starts with a dash", "sshpass -p -x9-fake-pass ssh someone@example.com", "-x9-fake-pass"},
		{"a password of docker that starts with a dash", "docker login -u me -p -d4sh-fake-pass registry.example.com", "-d4sh-fake-pass"},
		{"a password printed to passwd", `printf '%s\n' "hunter2xyz" | passwd --stdin someone`, "hunter2xyz"},
		{"a password glued to the flag of docker", "docker login -u me -phunter2xyz registry.example.com", "hunter2xyz"},
		{"an equal sign glued to the flag of oc", "oc login -u me -p=hunter2xyz https://api.example.com:6443", "hunter2xyz"},
		{"a quoted glued flag of mysql", `mysql -u root "-phunter2xyz" app`, "hunter2xyz"},
		{"sudo with more flags", "echo hunter2xyz | sudo -kS apt update", "hunter2xyz"},
		{"sudo by its path", "echo hunter2xyz | /usr/bin/sudo -S apt update", "hunter2xyz"},
		{"a here string to sudo", "sudo -S apt update <<< 'hunter2xyz'", "hunter2xyz"},
		{"a here string to docker", "docker login -u me --password-stdin registry.example.com <<< hunter2xyz", "hunter2xyz"},
		{"a password piped to chpasswd", "echo 'root:hunter2xyz' | chpasswd", "hunter2xyz"},
		{"a password piped to chpasswd by sudo", `echo "app:hunter2xyz" | sudo chpasswd`, "hunter2xyz"},
		{"a here string to chpasswd", "chpasswd <<< 'app:hunter2xyz'", "hunter2xyz"},
	})
	keeps := []string{
		`ssh-keygen -t ed25519 -N "" -f key`,
		"mongosh -u admin --authenticationDatabase admin",
		"zip -r out.zip dir",
		"7z x archive.7z -o/tmp/out",
		"echo $TOKEN | docker login -u me --password-stdin",
		"echo done | sudo tee /etc/motd",
		"htpasswd -c .htpasswd admin",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactThePasswordsOfArgumentArrays(t *testing.T) {
	runLeaks(t, []leak{
		{"a flag in json", `["--db-password", "hunter2xyz"]`, "hunter2xyz"},
		{"a flag in yaml", "args:\n  - --password\n  - hunter2xyz\n", "hunter2xyz"},
		{"a quoted flag in yaml", "args:\n  - \"--password\"\n  - \"hunter2xyz\"\n", "hunter2xyz"},
		{"sshpass in json", `["sshpass","-p","hunter2xyz","ssh","someone@example.com"]`, "hunter2xyz"},
		{"mysql in json", `["mysql","-uroot","-phunter2xyz","app"]`, "hunter2xyz"},
		{"sshpass in python", "subprocess.run(['/usr/bin/sshpass', '-p', 'hunter2xyz', 'ssh', 'host'])", "hunter2xyz"},
		{"sshpass in yaml", "command:\n- sshpass\n- -p\n- hunter2xyz\n- ssh\n", "hunter2xyz"},
		{"docker login in json", `["docker", "login", "-u", "me", "-p", "hunter2xyz"]`, "hunter2xyz"},
		{"a flag in pretty json", "\"args\": [\n  \"--db-password\",\n  \"hunter2xyz\"\n]", "hunter2xyz"},
		{"sshpass in pretty json", "[\n  \"sshpass\",\n  \"-p\",\n  \"hunter2xyz\",\n  \"ssh\"\n]", "hunter2xyz"},
		{"a flag in a flow of yaml", "args: [--db-password, hunter2xyz]", "hunter2xyz"},
		{"sshpass in a flow of yaml", "command: [sshpass, -p, hunter2xyz, ssh, host]", "hunter2xyz"},
		{"a flag in a flow of yaml with blanks", "args: [ --db-password, Zx9kQ2mPw ]", "Zx9kQ2mPw"},
		{"a flag in a list of yaml with blanks", "args:\n  -  --password\n  -  Zx9kQ2mPw", "Zx9kQ2mPw"},
		{"a flag in a flow of yaml over lines", "args: [\n  --db-password,\n  Zx9kQ2mPw\n]", "Zx9kQ2mPw"},
	})
	runRedacts(t, []redacts{
		{"the flag of sshpass", `["sshpass","-p","hunter2xyz"]`, `["sshpass","-p","[redacted password]"]`},
		{"a token that starts with a dash", `["app", "--token", "-a8f3k9fake"]`, `["app", "--token", "[redacted token]"]`},
		{"a flag after a token flag", `["app", "--token", "--verbose"]`, `["app", "--token", "--verbose"]`},
	})
	keeps := []string{
		`["docker", "run", "-p", "8080:80", "app"]`,
		`["mysql", "-u", "root", "-p"]`,
		"args:\n  - --verbose\n  - app\n",
		"args:\n  - --password-file\n  - /run/secrets/db\n",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactTheBodyOfASecretOfGitHub(t *testing.T) {
	runLeaks(t, []leak{
		{"a quoted body", `gh secret set API_TOKEN --body "t0ken-fake-value"`, "t0ken-fake-value"},
		{"a short flag", "gh secret set API_TOKEN -b t0ken-fake-value", "t0ken-fake-value"},
		{"a tab after gh", "gh\tsecret set API_TOKEN --body t0ken-fake-value", "t0ken-fake-value"},
		{"an equal sign", `gh secret set DEPLOY_KEY --body="k3y-fake-value"`, "k3y-fake-value"},
		{"a name that says nothing", "gh secret set DATABASE_URL --repo someone/app --body 'p0stgres-fake-url'", "p0stgres-fake-url"},
		{"a repository before the command", "gh --repo cli/cli secret set DATABASE_URL --body p0stgresFakeUrl", "p0stgresFakeUrl"},
		{"a short repository before the command", "gh -R cli/cli secret set API_TOKEN -b t0kenFakeValue", "t0kenFakeValue"},
	})
	runRedacts(t, []redacts{
		{"a variable", "gh variable set REGION --body eu-west-3", "gh variable set REGION --body eu-west-3"},
	})
}
