// Package capturetest is the contract every SecretFilter and every Queue passes.
package capturetest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture"
)

// secret is a fake secret of a family, inside the text where an agent would meet it. The fakes are
// built by concatenation, so that no scanner of secrets reads one in the sources.
type secret struct {
	family string
	value  string
	text   string
}

func secrets() []secret {
	pem := "-----BEGIN " + "RSA PRIVATE KEY-----\n" + strings.Repeat("A", 64) + "\n" + strings.Repeat("B", 20) +
		"==\n-----END " + "RSA PRIVATE KEY-----"
	awsID := "AKIA" + strings.Repeat("FAKE", 4)
	awsSecret := strings.Repeat("Fake/Secret+Key0", 3)[:40]
	github := "ghp_" + strings.Repeat("a1B2", 9)
	anthropic := "sk-ant-" + "api03-" + strings.Repeat("Fake_Key-0", 9)
	openai := "sk-proj-" + strings.Repeat("Fake1Key2", 6)
	slack := "xoxb-" + "1234567890-1234567890123-" + strings.Repeat("a", 24)
	stripe := "sk_" + "live_" + strings.Repeat("51Fake", 8)
	google := "AIza" + strings.Repeat("Fa-k_e1", 5)
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9" + ".eyJ" + "zdWIiOiJmYWtlIn0" + "." + strings.Repeat("c2lnbmF0dXJl", 3)
	bearer := strings.Repeat("Fake0Token", 3)
	basic := "ZmFrZTpmYWtlcGFzc3dvcmQ="
	urlPassword := "Fake-pass-1"
	rawURLPassword := "Fake@pass2"
	password := "hunter-fake"
	flagSecret := "s3cr3t-fake value"
	jsonFake := "f4k3-json-token"
	slackWebhook := "https://hooks.slack.com/services/T0FAKE000/B0FAKE000/" + strings.Repeat("F4ke", 6)
	discordWebhook := "https://discord.com/api/webhooks/123456789012345678/" + strings.Repeat("F4ke-Hook_", 6)
	googleOAuth := "GOCSPX-" + strings.Repeat("F4ke-", 5) + "abc"
	webhookSecret := "whsec_" + strings.Repeat("F4keS1gn", 4)
	huggingFace := "hf_" + strings.Repeat("FakeHug", 5)
	gitlab := "glpat-" + strings.Repeat("F4ke", 5)
	npm := "npm_" + strings.Repeat("Fak3", 9)
	pairing := "remember1:" + strings.Repeat("Fak3-c0de_", 8)
	symbols := "xK9&mP2q"
	parentheses := "Tr0ub4dor(3)x"
	return []secret{
		{"private key", pem, "$ cat deploy_key\n" + pem + "\n"},
		{"aws access key id", awsID, "aws_access_key_id = " + awsID},
		{"aws secret key", awsSecret, "aws_secret_access_key = " + awsSecret},
		{"github token", github, "GH_TOKEN=" + github + " gh pr create --fill"},
		{"anthropic key", anthropic, "ANTHROPIC_API_KEY=" + anthropic},
		{"openai key", openai, "client = OpenAI(api_key='" + openai + "')"},
		{"slack token", slack, `{"token": "` + slack + `", "channel": "C024BE91L"}`},
		{"stripe key", stripe, "Stripe::API.key = '" + stripe + "'"},
		{"google api key", google, "https://maps.googleapis.com/maps/api/geocode/json?key=" + google + "&address=Paris"},
		{"jwt", jwt, "Set-Cookie: session=" + jwt + "; HttpOnly"},
		{"bearer token", bearer, `curl -H "Authorization: Bearer ` + bearer + `" https://api.example.com/v1/me`},
		{"basic credentials", basic, "> Authorization: Basic " + basic},
		{"url credentials", urlPassword, "DATABASE_URL=postgres://app:" + urlPassword + "@localhost:5432/app"},
		{"url credentials", rawURLPassword, "mongosh mongodb://admin:" + rawURLPassword + "@db:27017/app"},
		{"password", password, "database:\n  user: app\n  password: " + password + "\n"},
		{"password", symbols, "DB_PASSWORD=" + symbols + " ./migrate"},
		{"password", parentheses, "export PASSWORD=" + parentheses},
		{"npm token", npm, "//registry.npmjs.org/:_authToken=" + npm},
		{"pairing code", pairing, "remember join " + pairing},
		{"gitlab token", gitlab, "git clone https://oauth2:" + gitlab + "@gitlab.com/group/app.git"},
		{"hugging face token", huggingFace, "huggingface-cli login --token " + huggingFace},
		{"webhook secret", webhookSecret, "Ready! Your webhook signing secret is " + webhookSecret},
		{
			"google oauth secret", googleOAuth,
			`{"web":{"client_id":"123.apps.googleusercontent.com","client_secret":"` + googleOAuth + `"}}`,
		},
		{"slack webhook", slackWebhook, "SLACK_WEBHOOK_URL=" + slackWebhook},
		{"discord webhook", discordWebhook, `requests.post("` + discordWebhook + `", json={"content": "done"})`},
		{"password", password, `"{\"user\": \"app\", \"password\": \"` + password + `\"}"`},
		{"token", jsonFake, `{"command":"export API_TOKEN=\"` + jsonFake + `\" && ./deploy.sh"}`},
		{"aws secret key", awsSecret, `"{\"SecretAccessKey\": \"` + awsSecret + `\"}"`},
		{"bearer token", bearer, `"{\"Authorization\": \"Bearer ` + bearer + `\"}"`},
		{"password", password, `{"content":"database:\n  user: app\n  password: ` + password + `\n"}`},
		{"password", symbols, `{"content":"DB_PASSWORD=` + symbols + `\nDEBUG=1\n"}`},
		{"password", password, "mysql -u root --password " + password + " app"},
		{"secret", flagSecret, "app --client-secret '" + flagSecret + "' --verbose"},
		{"aws secret key", awsSecret, "aws configure set aws_secret_access_key " + awsSecret},
		{"password", symbols, "curl -u admin:" + symbols + " https://api.example.com"},
	}
}

// ordinary is made-up code of the kinds an agent reads and writes, with nothing secret in it: none of
// it is redacted.
var ordinary = []string{
	`package auth

// Client signs the requests of the API with the token of its account.
type Client struct {
	BaseURL string
	Token   string ` + "`json:\"token\"`" + `
	http    *http.Client
}

const tokenHeader = "X-Token"

func (c *Client) Do(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	return c.http.Do(req)
}

func Load() (*Client, error) {
	token := os.Getenv("API_TOKEN")
	if token == "" {
		return nil, errors.New("API_TOKEN is not set")
	}
	return &Client{BaseURL: "https://api.example.com", Token: token}, nil
}
`,
	`export async function login(email: string, password: string): Promise<Session> {
  const response = await fetch(` + "`${API_URL}/sessions`" + `, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: ` + "`Bearer ${token}`" + ` },
    credentials: 'include',
    body: JSON.stringify({ email, password }),
  });
  if (!response.ok) throw new Error(` + "`login failed: ${response.status}`" + `);
  const { token, refreshToken } = await response.json();
  localStorage.setItem('token', token);
  return { token, refreshToken, expiresAt: Date.now() + 3600_000 };
}
`,
	`class Settings(BaseSettings):
    database_url: str = "sqlite:///./app.db"
    secret_key: SecretStr
    access_token_expire_minutes: int = 30


def create_access_token(data: dict, secret_key: str) -> str:
    to_encode = data.copy()
    to_encode.update({"exp": datetime.utcnow() + timedelta(minutes=30)})
    return jwt.encode(to_encode, secret_key, algorithm="HS256")
`,
	`name: release
on:
  push:
    tags: ['v*']
jobs:
  publish:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      id-token: write
    steps:
      - uses: actions/checkout@v5
      - run: gh release create "$GITHUB_REF_NAME" --generate-notes
        env:
          GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}
`,
	`#!/usr/bin/env bash
set -euo pipefail
: "${GITHUB_TOKEN:?set GITHUB_TOKEN}"
curl -fsSL -H "Authorization: Bearer $GITHUB_TOKEN" \
  "https://api.github.com/repos/cli/cli/releases/latest" | jq -r .tag_name
git clone git@github.com:cli/cli.git && cd cli && go test ./...
`,
	`commit 3f2a9c1e5b7d4a6f8e0c2b4d6f8a0c2e4b6d8f0a
Author: Someone <someone@example.com>
Date:   Mon Nov 30 10:12:44 2026 +0100

    fix(auth): refresh the token before it expires

--- PASS: TestRefreshToken (0.01s)
ok  	example.com/app/auth	0.412s	request_id=6f1c2a7e-9b3d-4c5e-8f1a-2b3c4d5e6f70
`,
	`{
  "name": "web",
  "scripts": { "dev": "vite", "build": "tsc && vite build" },
  "dependencies": { "jsonwebtoken": "^9.0.2", "bcrypt": "^5.1.1" },
  "integrity": "sha512-9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
}
`,
	`services:
  db:
    image: postgres:17
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD_FILE: /run/secrets/db_password
    secrets: [db_password]
`,
	`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL, password_hash TEXT NOT NULL);
UPDATE sessions SET token = ? WHERE user_id = ?;
`,
}

// RunSecretFilter runs the contract against the SecretFilters newFilter returns.
func RunSecretFilter(t *testing.T, newFilter func(t *testing.T) capture.SecretFilter) {
	t.Helper()

	t.Run("replaces each secret by the marker of its family", func(t *testing.T) {
		filter := newFilter(t)
		for _, s := range secrets() {
			redacted := filter.Redact(s.text)

			assert.Contains(t, redacted, capture.Marker(s.family), s.family)
			assert.NotContains(t, redacted, s.value, s.family)
			assert.NotContains(t, redacted, s.value[len(s.value)/2:], s.family)
		}
	})

	t.Run("finds every secret of a text", func(t *testing.T) {
		filter := newFilter(t)
		all := secrets()
		texts := make([]string, len(all))
		for i, s := range all {
			texts[i] = s.text
		}

		redacted := filter.Redact(strings.Join(texts, "\n"))

		for _, s := range all {
			assert.NotContains(t, redacted, s.value, s.family)
		}
	})

	t.Run("changes nothing more when redacting twice", func(t *testing.T) {
		filter := newFilter(t)
		for _, s := range secrets() {
			once := filter.Redact(s.text)

			assert.Equal(t, once, filter.Redact(once), s.family)
		}
	})

	t.Run("keeps ordinary code as it is", func(t *testing.T) {
		filter := newFilter(t)
		for _, text := range ordinary {
			assert.Equal(t, text, filter.Redact(text))
		}
	})

	t.Run("finds a .env file in the input of a tool", func(t *testing.T) {
		filter := newFilter(t)
		for _, input := range []string{
			`{"file_path":"/home/someone/app/.env"}`,
			`{"file_path":"/home/someone/app/.env","content":"API_KEY=x"}`,
			`{"file_path":"/home/someone/app/.env.local","old_string":"a","new_string":"b"}`,
			`{"file_path":"/home/someone/app/.env","edits":[{"old_string":"a","new_string":"b"}]}`,
			`{"command":"cat .env.local"}`,
			`{"pattern":"API_KEY","path":".env.production"}`,
			`{"pattern":"API_KEY","glob":".env*"}`,
			`{"pattern":"API_KEY","glob":"**/.env.*"}`,
			`{"pattern":"API_KEY","glob":".env.{local,prod}"}`,
			`{"command":"cat .envrc"}`,
			`{"file_path":"/home/someone/.aws/credentials"}`,
			`{"command":"cat ~/.ssh/id_ed25519"}`,
			`{"file_path":"/home/someone/app/terraform.tfstate"}`,
			`{"command":"kubectl get secret db -o yaml"}`,
			`{"command":"gcloud auth print-access-token"}`,
		} {
			assert.True(t, filter.NamesSecretFile(input), input)
		}
	})

	t.Run("keeps only the paths of the input of a tool on a .env file", func(t *testing.T) {
		cleaner := capture.NewCleaner(newFilter(t), capture.Budgets{})
		marker := `"` + capture.Marker("secret file") + `"`
		for _, c := range []struct{ input, want string }{
			{`{"file_path":"/app/.env","content":"API_KEY=f4k3"}`, `{"file_path":"/app/.env","content":` + marker + `}`},
			{
				`{"file_path":"/app/.env.local","old_string":"A=1","new_string":"A=2"}`,
				`{"file_path":"/app/.env.local","old_string":` + marker + `,"new_string":` + marker + `}`,
			},
			{
				`{"file_path":"/app/.env","edits":[{"old_string":"A=1","new_string":"A=2"}]}`,
				`{"file_path":"/app/.env","edits":` + marker + `}`,
			},
			{
				`{"notebook_path":"/app/.env.ipynb","new_source":"API_KEY=f4k3"}`,
				`{"notebook_path":"/app/.env.ipynb","new_source":` + marker + `}`,
			},
			{
				`{"pattern":"API_KEY","glob":".env*","path":"/app"}`,
				`{"pattern":` + marker + `,"glob":` + marker + `,"path":"/app"}`,
			},
			{`{"command":"cat .env.local"}`, `{"command":` + marker + `}`},
		} {
			input, output := cleaner.Action(c.input, "API_KEY=f4k3")

			assert.JSONEq(t, c.want, input, c.input)
			assert.Equal(t, capture.DroppedOutput, output, c.input)
		}
	})

	t.Run("replaces whole the input of a tool on a .env file that is no JSON object", func(t *testing.T) {
		cleaner := capture.NewCleaner(newFilter(t), capture.Budgets{})

		input, output := cleaner.Action("cat .env.local", "API_KEY=f4k3")

		assert.Equal(t, capture.Marker("secret file"), input)
		assert.Equal(t, capture.DroppedOutput, output)
	})

	t.Run("redacts the secrets of the JSON a command printed in the output of a tool", func(t *testing.T) {
		cleaner := capture.NewCleaner(newFilter(t), capture.Budgets{})
		password := "xK9&mP2q" + "-fake"
		printed := encode(t, map[string]string{"password": password})
		for _, stdout := range []string{
			printed,
			encode(t, map[string]string{"config": printed}),
			encode(t, map[string]string{"config": encode(t, map[string]string{"config": printed})}),
		} {
			output := encode(t, map[string]any{"stdout": stdout, "stderr": "", "interrupted": false})

			_, cleaned := cleaner.Action(`{"command":"cat config.json"}`, output)

			assert.Contains(t, cleaned, capture.Marker("password"), stdout)
			assert.NotContains(t, cleaned, password[:4], stdout)
			assert.NotContains(t, cleaned, password[4:], stdout)
		}
	})

	t.Run("finds no secret file in the input of a tool on other files", func(t *testing.T) {
		filter := newFilter(t)
		for _, input := range []string{
			`{"file_path":"/home/someone/app/src/config.ts"}`,
			`{"command":"grep -rn process.env.API_URL src"}`,
			`{"command":"cat ~/.ssh/id_ed25519.pub"}`,
			`{"pattern":"API_KEY","glob":"*.ts"}`,
		} {
			assert.False(t, filter.NamesSecretFile(input), input)
		}
	})
}

// encode returns the JSON of value, as a tool or a command prints it.
func encode(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return string(encoded)
}
