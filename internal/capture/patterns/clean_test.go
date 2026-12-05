package patterns_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/patterns"
)

// longKey is a private key of about two kilobytes, longer than what an output keeps of its head.
var longKey = "-----BEGIN " + "RSA PRIVATE KEY-----\n" + strings.Repeat(strings.Repeat("K", 64)+"\n", 30) +
	"-----END " + "RSA PRIVATE KEY-----"

func TestCleanerRedactsASecretTheCutWouldSplit(t *testing.T) {
	jwt := "eyJ" + "hbGciOiJIUzI1NiJ9" + ".eyJ" + strings.Repeat("zdWIiOiJmYWtlIn0", 8) + "." + strings.Repeat("c2lnbmF0dXJl", 12)
	cleaner := capture.NewCleaner(patterns.New(), capture.Budgets{})
	for _, secret := range []struct{ family, text string }{{"private key", longKey}, {"jwt", jwt}} {
		// The middle of the output, where the cut of the text as it is would fall, is inside the secret.
		output := strings.Repeat("a", 900) + "\n" + secret.text + "\n" + strings.Repeat("b", 3000)

		_, cleaned := cleaner.Action(`{"command":"cat key"}`, output)

		assert.LessOrEqual(t, len(cleaned), capture.DefaultOutputBudget, secret.family)
		assert.Contains(t, cleaned, "\n"+capture.Marker(secret.family)+"\n", secret.family)
		for i := 0; i+12 <= len(secret.text); i += 6 {
			assert.NotContains(t, cleaned, secret.text[i:i+12], secret.family)
		}
	}
}

func TestCleanerMeasuresTheBudgetOnTheRedactedText(t *testing.T) {
	cleaner := capture.NewCleaner(patterns.New(), capture.Budgets{Output: 1 << 10})

	_, cleaned := cleaner.Action(`{"command":"cat deploy_key"}`, "$ cat deploy_key\n"+longKey+"\ndone\n")

	assert.Equal(t, "$ cat deploy_key\n[redacted private key]\ndone\n", cleaned)
}

func TestCleanerKeepsOnlyThePathOfAnInputOnADotEnvFile(t *testing.T) {
	cleaner := capture.NewCleaner(patterns.New(), capture.Budgets{})

	input, output := cleaner.Action(`{"file_path":"/app/.env","content":"DEBUG=1"}`, "File created")

	assert.JSONEq(t, `{"file_path":"/app/.env","content":"[redacted secret file]"}`, input)
	assert.Equal(t, capture.DroppedOutput, output)
}

// megabyte is a megabyte of what a turn holds: code, logs, configuration, and a few secrets.
func megabyte() string {
	chunk := ordinaryChunk + "DB_PASSWORD=xK9&mP2q\nAuthorization: Bearer " + strings.Repeat("Fake0Token", 3) +
		"\n" + rsaKey + "\n"
	return strings.Repeat(chunk, (1<<20)/len(chunk)+1)[:1<<20]
}

const ordinaryChunk = `func (c *Client) Do(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	return c.http.Do(req)
}
--- PASS: TestRefreshToken (0.01s)
ok  	example.com/app/auth	0.412s
services:
  db:
    image: postgres:17
    environment:
      POSTGRES_USER: app
`

func BenchmarkCleanerAction(b *testing.B) {
	cleaner := capture.NewCleaner(patterns.New(), capture.Budgets{})
	for _, c := range []struct{ name, output string }{
		{"a megabyte of a turn", megabyte()},
		{"a megabyte of first lines of private keys", strings.Repeat("-----BEGIN "+"PRIVATE KEY-----\n", (1<<20)/28)},
		{"a megabyte of a turn in json", jsonOutput(b, megabyte())},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(c.output)))
			for b.Loop() {
				cleaner.Action(`{"command":"go test ./..."}`, c.output)
			}
		})
	}
}

// jsonOutput returns the response of the shell tool that printed stdout, as the agent gives it.
func jsonOutput(b *testing.B, stdout string) string {
	b.Helper()
	output, err := json.Marshal(map[string]any{"stdout": stdout, "stderr": "", "interrupted": false})
	if err != nil {
		b.Fatalf("encode the output: %v", err)
	}
	return string(output)
}
