package patterns_test

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture/patterns"
)

// randomTokens returns n tokens drawn from alphabet, of 24 to 64 characters, the same at each run:
// the shape of the secrets no rule names.
func randomTokens(n int, alphabet string) []string {
	r := rand.New(rand.NewPCG(1, 2))
	tokens := make([]string, n)
	for i := range tokens {
		var b strings.Builder
		for range 24 + r.IntN(41) {
			b.WriteByte(alphabet[r.IntN(len(alphabet))])
		}
		tokens[i] = b.String()
	}
	return tokens
}

const (
	base62 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	std64  = base62 + "+/"
	url64  = base62 + "-_"
)

func TestRedactTokensThatLookGenerated(t *testing.T) {
	filter := patterns.New()
	for _, alphabet := range []string{base62, std64, url64} {
		missed := 0
		tokens := randomTokens(300, alphabet)
		for _, token := range tokens {
			for _, text := range []string{"export WEATHER=" + token, "the response held " + token + ".", `{"x": "` + token + `"}`} {
				redacted := filter.Redact(text)
				if strings.Contains(redacted, token[:len(token)/2]) || strings.Contains(redacted, token[len(token)/2:]) {
					missed++
				}
			}
		}

		// A token of letters alone, of two kinds of characters, reads as a name: at most a few are.
		assert.LessOrEqual(t, missed, 3*len(tokens)/50, alphabet)
	}
}

func TestRedactKeepsTokensThatLookWritten(t *testing.T) {
	keeps := []string{
		"commit 3f2a9c1e5b7d4a6f8e0c2b4d6f8a0c2e4b6d8f0a",
		"sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"request_id=6f1c2a7e-9b3d-4c5e-8f1a-2b3c4d5e6f70",
		"=== RUN   TestRedactTheValueBesideASecretName/the_env_of_a_kubernetes_container",
		"ok  \tgithub.com/hubloo/remember/internal/capture/patterns\t8.319s",
		"internal/capture/patterns/assignment_test.go:42:12: undefined: redactBlockScalars",
		"web-deployment-7d9f8b6c5d-x2k4p   1/1     Running   0          3d4h",
		"func parseOAuth2CallbackHandlerV3(ctx context.Context) error",
		"const x509CertificateRevocationListURL = \"\"",
		"import { useInfiniteQueryWithPrefetch2 } from '@tanstack/react-query'",
		"/home/someone/src/github.com/hubloo/remember/internal/capture/patterns/random_test.go",
		"https://github.com/hubloo/remember/blob/main/internal/capture/patterns/assignment.go#L42",
		`"integrity": "sha512-z4PhNX7vuL3xVChQ1m2AB9Yg5AULVxXcg/SpIdNs6c5H0NE8XYXysP+DGNKHfuwvY7kxvUdBeoGlODJ6+SfaPg=="`,
		"github.com/stretchr/testify v1.11.1 h1:7s2iGBzp5EwR7/aIZr8ao5+dra3wiQyKjjFuvgVKBPg=",
		"2026-12-05T10:00:00.123456789Z INFO server listening on 127.0.0.1:8443",
		"TestRedactTheDataOfKubernetesSecretsInEveryForm",
		"--------------------------------------------------------",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"kubernetes_secret_v1_test_helper_for_every_form",
	}
	cases := make([]redacts, len(keeps))
	for i, text := range keeps {
		cases[i] = redacts{name: text, text: text, want: text}
	}
	runRedacts(t, cases)
}
