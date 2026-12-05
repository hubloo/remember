package patterns_test

import (
	"strings"
	"testing"
)

func TestRedactSecretAssignments(t *testing.T) {
	opaque := strings.Repeat("f4k3", 6)
	runRedacts(t, []redacts{
		{
			"an environment file", "DB_HOST=localhost\nDB_PASSWORD=hunter\nSESSION_SECRET=keyboardcat\n",
			"DB_HOST=localhost\nDB_PASSWORD=[redacted password]\nSESSION_SECRET=[redacted secret]\n",
		},
		{"an export", `export NPM_TOKEN="npm-fake-value"`, `export NPM_TOKEN="[redacted token]"`},
		{"a variable of a command", "API_KEY=letmein ./deploy.sh", "API_KEY=[redacted key] ./deploy.sh"},
		{"a flag", "psql --password=hunter --host=db", "psql --password=[redacted password] --host=db"},
		{
			"yaml", "database:\n  user: app\n  password: hunter # dev only\n",
			"database:\n  user: app\n  password: [redacted password] # dev only\n",
		},
		{"a yaml list", "env:\n  - POSTGRES_PASSWORD=postgres\n", "env:\n  - POSTGRES_PASSWORD=[redacted password]\n"},
		{"a kubernetes secret", "data:\n  password: cGFzc3dvcmQ=\n", "data:\n  password: [redacted password]\n"},
		{
			"json", `{"user": "app", "password": "hunter", "clientSecret": "f4k3"}`,
			`{"user": "app", "password": "[redacted password]", "clientSecret": "[redacted secret]"}`,
		},
		{"an ini file", "[auth]\npassword = letmein\n", "[auth]\npassword = [redacted password]\n"},
		{"java properties", "spring.datasource.password=hunter", "spring.datasource.password=[redacted password]"},
		{"a connection string", "Server=db;User Id=app;Password=hunter;", "Server=db;User Id=app;Password=[redacted password]"},
		{"a query string", "/login?user=app&passwd=hunter&next=/ 302", "/login?user=app&passwd=[redacted password] 302"},
		{"a variable with symbols", "DB_PASSWORD=xK9&mP2q ./migrate", "DB_PASSWORD=[redacted password] ./migrate"},
		{"a variable with parentheses", "export PASSWORD=Tr0ub4dor(3)x", "export PASSWORD=[redacted password]"},
		{"a variable inside a string", `run("DB_PASSWORD=xK9&mP2q")`, `run("DB_PASSWORD=[redacted password]")`},
		{"a short name of a password", "SMTP_PASS=hunter2\nDB_PWD=hunter3", "SMTP_PASS=[redacted password]\nDB_PWD=[redacted password]"},
		{"credentials", "GIT_CREDENTIALS=someone:hunter2", "GIT_CREDENTIALS=[redacted credentials]"},
		{"the auth of npm", "//registry.npmjs.org/:_auth=ZmFrZTpodW50ZXI=", "//registry.npmjs.org/:_auth=[redacted credentials]"},
		{"the secret of rails", "SECRET_KEY_BASE=" + opaque, "SECRET_KEY_BASE=[redacted key]"},
		{"a hash of ruby", "{ 'password' => 'hunter', :token => 'f4k3' }", "{ 'password' => '[redacted password]', :token => '[redacted token]' }"},
		{"a literal in code", `const apiKey = "f4k3-v4lue";`, `const apiKey = "[redacted key]";`},
		{"a literal in go", `token := "f4k3"`, `token := "[redacted token]"`},
		{"a word with a digit", "the password: hunter2 works", "the password: [redacted password] works"},
		{"letters of another script", `DB_PASSWORD="Пароль"`, `DB_PASSWORD="[redacted password]"`},
		{"a header of a key", "X-Api-Key: " + opaque, "X-Api-Key: [redacted key]"},
		{"an opaque value of a key", "MAPBOX_KEY=" + opaque, "MAPBOX_KEY=[redacted key]"},
		{"an assignment in the value of another", "url: token=f4k3", "url: token=[redacted token]"},
		{"a key of one word", "apikey: f4k3", "apikey: [redacted key]"},
		{"a signing key", "SIGNING_KEY=letmein", "SIGNING_KEY=[redacted key]"},
		{"two on a line", "user=app password=hunter token=f4k3", "user=app password=[redacted password] token=[redacted token]"},
	})
}

func TestRedactKeepsAssignmentsThatHoldNoSecret(t *testing.T) {
	keeps := []string{
		"password := os.Getenv(\"DB_PASSWORD\")",
		"token, err := source.Token()",
		"Password: cfg.Password,",
		"Token: token,",
		"if password == \"\" {",
		"self.token = token",
		"connect(host=host, password=password)",
		"TOKEN = os.environ[\"TOKEN\"]",
		"const API_KEY = process.env.API_KEY;",
		"apiKey: import.meta.env.VITE_API_KEY,",
		"  password: string;",
		"  token?: string",
		"api_key: str = Field(default=None)",
		"secret: SecretStr",
		"let token = String::new();",
		"password: z.string().min(8),",
		"export GITHUB_TOKEN=$(gh auth token)",
		"export GITHUB_TOKEN=\"$(gh auth token)\"",
		"token: ${{ secrets.GITHUB_TOKEN }}",
		"password: \"{{ .Values.db.password }}\"",
		"log.Printf(\"refreshed the token: %s\", id)",
		"return fmt.Errorf(\"read the token: %w\", err)",
		"secret: false",
		"\"password\": null,",
		"\"password\": \"Password\",",
		"\"newPassword\": \"New password\",",
		"max_tokens: 4096",
		"input_tokens=120",
		"token_count: 12",
		"password_hash: ${HASH}",
		"secretName: database-credentials",
		"cache_key: user-profile",
		"sort_key = \"created_at\"",
		"primary_key: true",
		"_ = token",
		"PUBLIC_KEY=" + strings.Repeat("Zm4k", 8),
		"credentials: 'include',",
		"private_key: |",
		"type Config struct {\n\tToken string `env:\"REMEMBER_TOKEN\"`\n}",
		"WHERE token = $1",
		"UPDATE users SET password = ? WHERE id = ?",
		"<input type=\"password\" name=\"password\">",
		"Set GITHUB_TOKEN=<your token> first.",
		": \"${GITHUB_TOKEN:?set GITHUB_TOKEN}\"",
		"token=${API_TOKEN:-fallback}",
		"permissions:\n  id-token: write\n",
		"PWD=/home/someone/app\nOLDPWD=/home/someone",
		"credentials: 'same-origin',",
		"credentials: \"omit\"",
		"withCredentials: true,",
		"basic_auth: false",
		"'password' => env('DB_PASSWORD'),",
		"tokens.map(token => token.trim())",
		"token=getToken();",
		"password=os.getenv(\"DB_PASSWORD\")",
		"token=e.token,n=1;",
		"first_pass = compute()",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactNamesWithAQualifierOrAPrefix(t *testing.T) {
	awsSecret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	runLeaks(t, []leak{
		{"a qualifier of an environment", "DB_PASSWORD_PROD=hunter2xyz", "hunter2xyz"},
		{"a version", `JWT_SECRET_V2: "s3cr3t-v2-value"`, "s3cr3t-v2-value"},
		{"a number", "ENCRYPTION_KEY_1=Zm9vYmFyYmF6cXV4", "Zm9vYmFyYmF6cXV4"},
		{"a digit glued to the name", "ADMIN_PASSWORD2='adm1n-pa55'", "adm1n-pa55"},
		{"a word glued before the name", "dbpassword=hunter2xyz", "hunter2xyz"},
		{"a secret of one word", `"clientsecret": "cl1ent-s3cret"`, "cl1ent-s3cret"},
		{"the auth of a docker config", `{"auths": {"registry.example.com": {"auth": "dXNlcjpodW50ZXIy"}}}`, "dXNlcjpodW50ZXIy"},
		{"the identity token of a docker config", `{"identitytoken": "1d3nt1ty-t0ken"}`, "1d3nt1ty-t0ken"},
		{"a personal access token", "AZURE_DEVOPS_EXT_PAT=p4t0123456789abcdef", "p4t0123456789abcdef"},
		{"the password of an odbc string", "Driver={ODBC Driver 18};Server=db;UID=sa;PWD=Str0ngPass1;", "Str0ngPass1"},
		{"an aws secret key of an environment", "AWS_SECRET_ACCESS_KEY_PROD=" + awsSecret, awsSecret},
	})
}

func TestRedactKeepsTheWorkingFolderOfAShell(t *testing.T) {
	runRedacts(t, []redacts{
		{"a path", "PWD=/home/someone/app", "PWD=/home/someone/app"},
		{"a path of the home", "PWD=~/app", "PWD=~/app"},
	})
}

func TestRedactTheWholeValueOfANameThatStartsItsLine(t *testing.T) {
	runLeaks(t, []leak{
		{"parentheses in yaml", "services:\n  db:\n    environment:\n      POSTGRES_PASSWORD: Xy7(abc)!\n", "Xy7(abc)!"},
		{"angle brackets in ini", "[db]\npassword = P<ssw0rd>9\n", "P<ssw0rd>9"},
		{"brackets in yaml", "password: Xy7[abc]9", "Xy7[abc]9"},
		{"an ampersand in yaml", "password: xK9&mP2q", "xK9&mP2q"},
		{"an ampersand in properties", "spring.datasource.password = Xy7&abc9", "Xy7&abc9"},
		{"a yaml line inside a json string", `{"content":"db:\n  password: xK9&mP2q\n"}`, "xK9&mP2q"},
		{"the last yaml line of a json string", `{"content":"db:\n  password: xK9&mP2q"}`, "xK9&mP2q"},
		{"a name that starts a string", `{"content":"password: xK9&mP2q"}`, "xK9&mP2q"},
		{"a default of a python field", `password: str = "hunter2xyz"`, "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"a comment after the value", "password: Xy7&abc9 # rotated monthly", "password: [redacted password] # rotated monthly"},
		{"the closing of a json string", `{"content":"password: xK9&mP2q"}`, `{"content":"password: [redacted password]"}`},
		{"a word alone", "passwd:         files systemd", "passwd:         [redacted password]"},
	})
}

func TestRedactKeepsTheCodeAfterANameThatStartsItsLine(t *testing.T) {
	keeps := []string{
		"password = request.form['password']",
		"    \"password\": request.form[\"password\"],",
		"token = settings.DATABASES['default']['TOKEN']",
		"  password: await bcrypt.hash(input.password, 10),",
		"  token: Option<String>,",
		"  password: string | null;",
		"  secret: []byte,",
		"api_key: str = Field(default=None)",
		"password: Optional[str] = None",
		"token: str = \"\"",
		"password = getpass.getpass()",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactSecretsNamedWithoutASeparator(t *testing.T) {
	vault := "hvs" + "." + strings.Repeat("F4keV4ult", 3)
	runLeaks(t, []leak{
		{"a netrc file", "machine api.example.com login someone password hunter2xyz", "hunter2xyz"},
		{
			"a long line of a netrc",
			"machine api.example.com login someone account " + strings.Repeat("a", 300) + " password hunterpass",
			"hunterpass",
		},
		{"a password of vault", "====== Data ======\nKey         Value\n---         -----\npassword    hunter2xyz\n", "hunter2xyz"},
		{"a token of vault", "Key                  Value\n---                  -----\ntoken                " + vault + "\ntoken_accessor       abc\n", vault},
		{"a variable of fish", "set -gx DB_PASSWORD hunter", "hunter"},
		{"a qualifier of tests in fish", "set -gx DB_PASSWORD_TEST hunter", "hunter"},
		{"a quoted variable of fish", `set -gx DB_PASSWORD "Hunt3r!x"`, "Hunt3r!x"},
		{"a single quoted variable of fish", "set -Ux OPENAI_API_KEY 'Zx9kQ2mPwL7rT4vBn8'", "Zx9kQ2mPwL7rT4vBn8"},
		{"an env of a dockerfile", "ENV DB_PASSWORD hunterpass", "hunterpass"},
		{"a variable of csh", "setenv DB_PASSWORD hunterpass", "hunterpass"},
		{"a token pnpm keeps", "pnpm config set //registry.example.com/:_authToken NpmAuthValue", "NpmAuthValue"},
		{"a token yarn keeps", "yarn config set //registry.example.com/:_authToken NpmAuthValue", "NpmAuthValue"},
		{"the password of redis", "requirepass foobaredpass", "foobaredpass"},
		{"a name of camel case in fish", "set -gx dbPasswordCache hunter", "hunter"},
		{"a name of camel case on a line of a netrc", "machine api.example.com login someone dbPasswordCache hunterpass", "hunterpass"},
		{"a qualifier of tests in a table", "API_KEY_TEST        x9fakeKeyValue", "x9fakeKeyValue"},
		{"a cache after a key in a table", "API_KEY_CACHE        x9fakeKeyValue", "x9fakeKeyValue"},
		{"a token npm keeps", "npm config set //registry.example.com/:_authToken NpmAuthValue", "NpmAuthValue"},
		{"prose", "my db password is hunter2xyz, keep it safe", "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"prose without a secret", "Rotate the token every month.", "Rotate the token every month."},
		{"a word of another language", "the password is café", "the password is café"},
		{"a word of another language after the name", "le token généré", "le token généré"},
		{"a word in capitals with accents", "the password is Måneskjørt", "the password is [redacted password]"},
		{"a word of another script", "the password is Пароль", "the password is [redacted password]"},
		{"a word of another script and a capital", "the password is ΚωδικόςX", "the password is [redacted password]"},
		{"a bang that ends a password", "my db password is Hunt3r!", "my db password is [redacted password]"},
		{"a dot that ends a password", "set -gx DB_PASSWORD hunter2.", "set -gx DB_PASSWORD [redacted password]"},
		{"a quoted word in prose", `the token "hunter" is weak`, `the token "hunter" is weak`},
		{"a column of sql", "api_token VARCHAR(64) NOT NULL,", "api_token VARCHAR(64) NOT NULL,"},
		{"a parameter of go", "func New(token *oauth2.Token, secret []byte) *Client", "func New(token *oauth2.Token, secret []byte) *Client"},
		{"a test", "--- PASS: TestRefreshToken (0.01s)", "--- PASS: TestRefreshToken (0.01s)"},
		{"a flag that names a file", "app --token-file ./token --secret-name db", "app --token-file ./token --secret-name db"},
	})
}

func TestRedactTheDataOfAKubernetesSecret(t *testing.T) {
	runLeaks(t, []leak{
		{
			"data in yaml", "apiVersion: v1\ndata:\n  connection: c2VjcmV0LXZhbHVlLTEyMw==\n  user: YWRtaW4=\nkind: Secret\nmetadata:\n  name: db\n",
			"c2VjcmV0LXZhbHVlLTEyMw==",
		},
		{
			"string data in yaml", "kind: Secret\nstringData:\n  api-config: f4k3Str1ngD4ta\n  config.json: |\n    {\"endpoint\": \"x\", \"key\": \"f4k3Bl0ckV4lue\"}\n",
			"f4k3Str1ngD4ta",
		},
		{
			"a block in yaml", "kind: Secret\nstringData:\n  settings.ini: |\n    endpoint = x\n    f4k3Bl0ckV4lue\n",
			"f4k3Bl0ckV4lue",
		},
		{
			"data in json", `{"apiVersion": "v1", "data": {"connection": "c2VjcmV0LXZhbHVlLTEyMw=="}, "kind": "Secret"}`,
			"c2VjcmV0LXZhbHVlLTEyMw==",
		},
	})
	runRedacts(t, []redacts{
		{
			"the names and the metadata", "kind: Secret\nmetadata:\n  name: db\ndata:\n  connection: c2VjcmV0\n",
			"kind: Secret\nmetadata:\n  name: db\ndata:\n  connection: [redacted secret]\n",
		},
		{"a config map", "kind: ConfigMap\ndata:\n  mode: fast\n", "kind: ConfigMap\ndata:\n  mode: fast\n"},
	})
}

func TestRedactTheDataOfKubernetesSecretsInEveryForm(t *testing.T) {
	value, other := "c2VjcmV0LXZhbHVlLTEyMw==", "b3RoZXItdmFsdWUtNDU2"
	runLeaks(t, []leak{
		{"a value that holds braces", `{"kind": "Secret", "data": {"config": "{\"a\": {}}", "connection": "` + value + `"}}`, value},
		{"a nested object", `{"kind": "Secret", "stringData": {"nested": {"k": "` + value + `"}}}`, value},
		{
			"json inside a json string",
			`{"stdout": "{\"kind\": \"Secret\", \"data\": {\"config\": \"{\\\"a\\\": 1}\", \"connection\": \"` + value + `\"}}"}`, value,
		},
		{
			"the items of kubectl get secrets -o json",
			`{"items": [{"data": {"a": "` + other + `"}, "kind": "Secret"}, {"data": {"b": "` + value + `"}, "kind": "Secret"}], "kind": "List"}`,
			value,
		},
		{"a quoted kind", "kind: \"Secret\"\ndata:\n  connection: " + value + "\n", value},
		{"a kind with a comment", "kind: Secret # the database\ndata:\n  connection: " + value + "\n", value},
		{"a kind in a list", "- kind: Secret\n  data:\n    connection: " + value + "\n", value},
		{"data first in a list", "items:\n- data:\n    connection: " + value + "\n  kind: Secret\n", value},
		{"a quoted key", "kind: Secret\ndata:\n  \"db connection\": " + value + "\n", value},
		{"a flow mapping", "kind: Secret\ndata: {user: YWRtaW4=, connection: " + value + "}\n", value},
		{
			"the items of kubectl get secrets -o yaml",
			"apiVersion: v1\nitems:\n- apiVersion: v1\n  data:\n    a: " + other + "\n  kind: Secret\n- apiVersion: v1\n  data:\n    b: " + value + "\n  kind: Secret\nkind: List\n",
			value,
		},
	})
	runRedacts(t, []redacts{
		{
			"the keys of the data in json", `{"kind": "Secret", "data": {"connection": "` + value + `"}, "type": "Opaque"}`,
			`{"kind": "Secret", "data": {"connection": "[redacted secret]"}, "type": "Opaque"}`,
		},
	})
}

func TestRedactTheWholeValueOfANameAfterThePrefixOfASearch(t *testing.T) {
	runLeaks(t, []leak{
		{"grep with a line number", "config/database.yml:12:  password: Xy7(abc)!", "Xy7(abc)!"},
		{"cat -n", "    12\t  password: Xy7[abc]9", "Xy7[abc]9"},
		{"an ini file in a search", "conf/db.ini:4:password = P<ssw0rd>9", "P<ssw0rd>9"},
		{"an ampersand in a search", "config/app.yml:7:    password: xK9&mP2q", "xK9&mP2q"},
		{"grep without a line number", "config/app.yml:  password: Xy7(abc)!", "Xy7(abc)!"},
		{"the line of a read", "    12→  password: Xy7(abc)!", "Xy7(abc)!"},
		{"a line of context of grep", "config/app.yml-12-  password: Xy7(abc)!", "Xy7(abc)!"},
	})
}

func TestRedactNamesWhoseAnyWordSaysSecret(t *testing.T) {
	runLeaks(t, []leak{
		{"a provider after a key", "API_KEY_OPENAI=0p3n41-fake-value", "0p3n41-fake-value"},
		{"a provider after a token", "TOKEN_GITHUB=g1thub-fake-value", "g1thub-fake-value"},
		{"a database after a password", "PASSWORD_DB=hunter2xyz", "hunter2xyz"},
		{"a use after a secret key", "SECRET_KEY_JWT=jwt-s1gn-fake", "jwt-s1gn-fake"},
		{"a region after a password", "DB_PASSWORD_EU=hunter2xyz", "hunter2xyz"},
		{"pw", "DB_PW=hunter2xyz", "hunter2xyz"},
		{"pass glued to a command", "SSHPASS=hunter2xyz", "hunter2xyz"},
		{"pass glued to a database", "DBPASS=hunter2xyz", "hunter2xyz"},
		{"a credential", "AZURE_CLIENT_CREDENTIAL=cr3d-fake-value", "cr3d-fake-value"},
		{"a variable of php", "$dbpass = 'hunter2xyz';", "hunter2xyz"},
		{"the store password of keytool", "keytool -importkeystore -storepass hunter2xyz -keystore app.jks", "hunter2xyz"},
		{"the key password of keytool", "keytool -genkey -keypass hunter2xyz -alias app", "hunter2xyz"},
		{"the secret string of aws", `{"Name": "prod/db", "SecretString": "s3cr3t-str1ng"}`, "s3cr3t-str1ng"},
		{"the secret of rails in yaml", "secret_key_base: " + strings.Repeat("a1B2", 8), strings.Repeat("a1B2", 8)},
		{"a provider after a key in lower case", "api_key_prod: x9fakeKeyValue", "x9fakeKeyValue"},
		{"a database after a password in a key of json", `{"db_password_main": "hunter2xyz"}`, "hunter2xyz"},
		{"a provider after a token at the start of a line", "token_github = g1thub-fake-value", "g1thub-fake-value"},
		{"a provider after a token in an export", "export token_github=g1thub-fake-value", "g1thub-fake-value"},
		{"a key in camel case", "dbPasswordMain: hunter2xyz", "hunter2xyz"},
		{"a key of json in camel case", `{"dbPasswordMain": "hunter2xyz"}`, "hunter2xyz"},
		{"a qualifier of tests after a password", "DB_PASSWORD_TEST=hunter2xyz", "hunter2xyz"},
		{"a qualifier of tests in a key of json", `{"api_key_test":"x9fakeKeyValue"}`, "x9fakeKeyValue"},
		{"a qualifier of a cache after a password", "export DB_PASSWORD_CACHE=hunter2xyz", "hunter2xyz"},
	})
	keeps := []string{
		"POSTGRES_PASSWORD_FILE: /run/secrets/db_password",
		"password_min_length: 12",
		"token_type: Bearer",
		"secret_name: db-credentials-v2",
		"access_token_expire_minutes: int = 30",
		"max_tokens: 4096",
		"token_url: https://oauth2.example.com/token2",
		"PASSWORD_POLICY=strong-2",
		"\"token_ids\": [101, 2023, 102]",
		"compass: north-2",
		"bypass_cache: 1",
		`credentialStr := s.Credentials.AccessKeyID + "/" + credentialScope`,
		"typeClientKeyExchange   uint8 = 16",
		`keyLogLabelClientTraffic   = "CLIENT_TRAFFIC_SECRET_0"`,
		"return &Signer{options: options, keyDerivator: v4Internal.NewSigningKeyDeriver()}",
		"userAuthGSSAPITokenReq := &userAuthGSSAPIToken{}",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactTheSecretArgumentsOfACall(t *testing.T) {
	runLeaks(t, []leak{
		{"a constant of php", "define( 'DB_PASSWORD', 'hunter2xyz' );", "hunter2xyz"},
		{"a default of getenv", `os.getenv("SECRET_KEY", "dj4ngo-fake-secret")`, "dj4ngo-fake-secret"},
		{"a default of laravel", "env('DB_PASSWORD', 'hunter2xyz')", "hunter2xyz"},
		{"a default of ruby", `ENV.fetch("API_TOKEN", "r4ils-fake-token")`, "r4ils-fake-token"},
		{"a setting", "config.set('password', 'hunter2xyz')", "hunter2xyz"},
		{"a header", `headers.set("X-Api-Key", "k3y-fake-value")`, "k3y-fake-value"},
		{"a fallback of node", "const secret = process.env.JWT_SECRET || 'jwt-fake-s3cret';", "jwt-fake-s3cret"},
		{"a fallback of typescript", `const token = process.env.API_TOKEN ?? "t0ken-fake-value";`, "t0ken-fake-value"},
		{"a fallback of python", `password = os.environ.get("DB_PASSWORD") or "hunter2xyz"`, "hunter2xyz"},
		{"a fallback of ruby", `token = ENV["API_TOKEN"] || "r4ils-fake-token"`, "r4ils-fake-token"},
		{"the auth of requests", "requests.get(url, auth=('admin', 'hunter2xyz'))", "hunter2xyz"},
		{"basic auth of requests", "HTTPBasicAuth('admin','hunter2xyz')", "hunter2xyz"},
		{"basic auth of go", `req.SetBasicAuth("admin","hunter2xyz")`, "hunter2xyz"},
		{"a flag among the items of an array", `["app", "-v", "--db-password", "hunter2xyz"]`, "hunter2xyz"},
		{"a qualifier of tests in a fallback", "const secret = process.env.JWT_SECRET_TEST || 'jwt-fake-s3cret';", "jwt-fake-s3cret"},
	})
	keeps := []string{
		`password := os.Getenv("DB_PASSWORD")`,
		`const req = opts.authTokenReq || "r3q-f4ke-v1";`,
		"localStorage.setItem('token', token);",
		`os.getenv("SECRET_KEY", default)`,
		`const token = process.env.API_TOKEN || "";`,
		`req.SetBasicAuth(user, password)`,
		`headers.set("Content-Type", "application/json")`,
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}

func TestRedactAKeyThatProseNames(t *testing.T) {
	key := strings.Repeat("3f2a9c1e", 4)
	runLeaks(t, []leak{
		{"an api key", "my openweather api key is " + key, key},
		{"a license key", "The license key LK-2041-ABCD-9921 expires soon.", "LK-2041-ABCD-9921"},
		{"a key that looks generated", "use the key 9fK2mQ7xL4pZ8wR1 for the staging bucket", "9fK2mQ7xL4pZ8wR1"},
	})
	runRedacts(t, []redacts{
		{"a key of a map", "the key user-42 is cached", "the key user-42 is cached"},
	})
}

func TestRedactTheBlockScalarOfASecretName(t *testing.T) {
	runLeaks(t, []leak{
		{"a literal block", "db:\n  password: |\n    hunter2xyz\n  user: app\n", "hunter2xyz"},
		{"a folded block", "db_password: >-\n  Xy7(abc)!\n", "Xy7(abc)!"},
		{"a block in a list", "- token: |\n    t0ken-fake-value\n", "t0ken-fake-value"},
		{"a block of lines", "secret: |\n  first-fake-line\n  second-fake-line\n", "second-fake-line"},
		{"a tab before the indicator", "password:\t|\n  hunter2xyz\n", "hunter2xyz"},
		{"spaces before the indicator", "password:   |\n  hunter2xyz\n", "hunter2xyz"},
		{"a tag", "password: !!str |\n  hunter2xyz\n", "hunter2xyz"},
		{"an anchor", "password: &db >-\n  hunter2xyz\n", "hunter2xyz"},
		{"a tag and an anchor", "password: &db !!str |-\n  hunter2xyz\n", "hunter2xyz"},
		{"a blank before the colon", "password : |\n  hunter2xyz\n", "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"the lines after the block", "password: |\n  hunter2xyz\nuser: app\n", "password: |\n  [redacted password]\nuser: app\n"},
		{"a description", "description: |\n  Rotate the password monthly.\n", "description: |\n  Rotate the password monthly.\n"},
	})
}

func TestRedactKeepsTheVerdictsOfGoTest(t *testing.T) {
	keeps := []string{
		"--- PASS: TestRedactTheValueBesideASecretName/the_env_of_a_kubernetes_container (0.00s)",
		"    --- PASS: TestQueue/appends_of_processes_keep_every_record (0.12s)",
		"--- SKIP: TestRemote/needs_a_network (0.00s)",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
	runLeaks(t, []leak{{"a pass of a configuration", "user: app\npass: hunter2/xyz\n", "hunter2/xyz"}})
}

func TestRedactAStringItsPrefixOpens(t *testing.T) {
	runLeaks(t, []leak{
		{"a raw string of python", `password = r"hunter2xyz"`, "hunter2xyz"},
		{"bytes of python", "token = b't0ken-fake-value'", "t0ken-fake-value"},
		{"a verbatim string of c#", `var password = @"hunter2xyz";`, "hunter2xyz"},
	})
	runRedacts(t, []redacts{
		{"a national string of sql", "ALTER LOGIN app WITH PASSWORD=N'hunter2xyz'", "ALTER LOGIN app WITH PASSWORD=N'[redacted password]'"},
		{"a raw string", `password = r"hunter2xyz"`, `password = r"[redacted password]"`},
		{"a call that starts like a prefix", "password = b(x)", "password = b(x)"},
	})
}

func TestRedactALongLineInATimeItsLengthBounds(t *testing.T) {
	units := []string{
		"my api key is a1b2, ",
		"the private key is k9, ",
		"-----END " + "PRIVATE KEY-----",
		"-----END " + "PRIVATE KEY-----\n",
		"password x1 ",
		"htpasswd -b ",
		`password: "x", `,
		`"password": "x", `,
		`\"password\": \"x\", `,
		"sshpass -p x ",
		"gh secret set ",
		"auth=('a', ",
		"echo x | sudo -S ",
		"echo x | chpasswd ",
		"sudo -S x <<< ",
		"mysql -p",
		`{"name":"password","value":"x"},`,
		`"value": `,
		"INSERT INTO t (password) VALUES (",
		"IDENTIFIED BY ",
		"PASSWORD $$",
		"[-a, ",
		`"--password", `,
		"- --password\n",
		"password:\n  x\n",
		"secrets:\n  ",
		"key ",
		"\\npassword ",
	}
	cases := make([]quick, len(units))
	for i, unit := range units {
		cases[i] = quick{name: unit, text: repeated(unit)}
	}
	insert := "INSERT INTO t (a, password) VALUES ("
	cases = append(cases,
		quick{name: "an insert of escaped strings", text: insert + repeated(`'a\'b', `)},
		quick{name: "an insert of escape strings", text: insert + repeated(`E'\'`)},
		quick{name: "an insert of dollars", text: insert + repeated("$a$x, ")},
		quick{name: "an insert of calls", text: insert + repeated("f(")},
		quick{name: "passwords never closed", text: repeated("password 'x\\")},
	)
	runQuick(t, cases)
}

func TestLongLinesAreQuick(t *testing.T) {
	runQuick(t, []quick{
		{"a name and a value", repeated("name: password value ")},
		{"names then a value", repeated("key=pw ") + "value: $V"},
		{"keys before commas", repeated("key=a,")},
		{"passwords without a value", repeated("password= ")},
		{"passwords of variables", repeated("PASSWORD=$")},
		{"keys before ampersands", repeated("key=a&")},
	})
}
