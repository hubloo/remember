package client_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// secret is the secret of the codes of the tests.
var secret = bytes.Repeat([]byte{7}, client.SecretSize)

// encodeCode returns the text of code, as the server makes it.
func encodeCode(t *testing.T, code *rememberv1.PairingCode) string {
	t.Helper()
	raw, err := proto.Marshal(code)
	require.NoError(t, err)
	return client.CodePrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// aCode is a code of a server at address in mtls, whose key has the fingerprint pin.
func aCode(address string, pin transport.Fingerprint) *rememberv1.PairingCode {
	return &rememberv1.PairingCode{
		Address: address, Mode: rememberv1.NetworkMode_NETWORK_MODE_MTLS, ServerKeyId: pin.String(),
		CodeId: "code-1", Secret: secret,
	}
}

func TestParseCodeReadsWhatTheCodeCarries(t *testing.T) {
	code := aCode("https://memory.example.com:7444", sha256.Sum256([]byte("key")))

	got, err := client.ParseCode("  " + encodeCode(t, code) + "\n")

	require.NoError(t, err)
	assert.True(t, proto.Equal(code, got))
}

func TestParseCodeTakesACodeThroughCloudflareWithoutAPin(t *testing.T) {
	code := &rememberv1.PairingCode{
		Address: "https://memory.example.com", Mode: rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE, CodeId: "code-1", Secret: secret,
	}

	got, err := client.ParseCode(encodeCode(t, code))

	require.NoError(t, err)
	assert.Equal(t, rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE, got.GetMode())
}

func TestParseCodeRefusesWhatIsNoCodeWithoutQuotingIt(t *testing.T) {
	valid := func() *rememberv1.PairingCode {
		return aCode("https://memory.example.com", sha256.Sum256([]byte("key")))
	}
	changed := func(change func(*rememberv1.PairingCode)) string {
		code := valid()
		change(code)
		return encodeCode(t, code)
	}
	for name, text := range map[string]string{
		"another prefix":   "remember2:" + encodeCode(t, valid())[len(client.CodePrefix):],
		"no prefix":        encodeCode(t, valid())[len(client.CodePrefix):],
		"padded":           encodeCode(t, valid()) + "==",
		"not base64url":    client.CodePrefix + "a+b/c",
		"not a code":       client.CodePrefix + base64.RawURLEncoding.EncodeToString([]byte{0xff, 0xff}),
		"no address":       changed(func(c *rememberv1.PairingCode) { c.Address = "" }),
		"plain http":       changed(func(c *rememberv1.PairingCode) { c.Address = "http://memory.example.com" }),
		"no identifier":    changed(func(c *rememberv1.PairingCode) { c.CodeId = "" }),
		"a short secret":   changed(func(c *rememberv1.PairingCode) { c.Secret = secret[:16] }),
		"no pin in mtls":   changed(func(c *rememberv1.PairingCode) { c.ServerKeyId = "" }),
		"a pin that is no": changed(func(c *rememberv1.PairingCode) { c.ServerKeyId = "not-a-fingerprint" }),
	} {
		_, err := client.ParseCode(text)

		require.ErrorIs(t, err, client.ErrInvalidCode, name)
		assert.NotContains(t, err.Error(), text[min(len(text), len(client.CodePrefix)):], name)
		assert.NotContains(t, err.Error(), "memory.example.com", name)
	}
}
