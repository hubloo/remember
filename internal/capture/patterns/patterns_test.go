package patterns_test

import (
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
			"a text full of first lines without their last", strings.Repeat("-----BEGIN "+"PRIVATE KEY-----\n", 1<<15),
			strings.Repeat("[redacted private key]\n", 1<<15),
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

func TestRedactKeepsTextWithoutSecrets(t *testing.T) {
	runRedacts(t, []redacts{
		{"empty", "", ""},
		{"prose", "The tests pass now.", "The tests pass now."},
	})
}
