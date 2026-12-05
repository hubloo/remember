package person_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/person"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// pairingCode is a code of the tests, of a server in mtls.
func pairingCode() *rememberv1.PairingCode {
	return &rememberv1.PairingCode{
		Address:     "https://memory.example.com:7444",
		Mode:        rememberv1.NetworkMode_NETWORK_MODE_MTLS,
		ServerKeyId: "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU",
		CodeId:      "AAECAwQFBgcICQoLDA0ODw",
		Secret:      bytes.Repeat([]byte{7}, person.SecretSize),
	}
}

func TestACodeReadsBackWhatItWrites(t *testing.T) {
	text, err := person.EncodeCode(pairingCode())
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(text, "remember1:"))
	assert.NotContains(t, text, "=", "base64url without padding")
	assert.Less(t, len(text), 200, "one word short enough to copy and paste")
	for _, pasted := range []string{text, " " + text + "\n"} {
		decoded, err := person.DecodeCode(pasted)
		require.NoError(t, err)
		assert.True(t, proto.Equal(pairingCode(), decoded))
	}
}

func TestACodeIsWrittenTheSameEveryTime(t *testing.T) {
	first, err := person.EncodeCode(pairingCode())
	require.NoError(t, err)
	second, err := person.EncodeCode(pairingCode())
	require.NoError(t, err)

	assert.Equal(t, first, second)
}

func TestACodeThatCannotBeWrittenIsRefused(t *testing.T) {
	code := pairingCode()
	code.Address = "\xff"

	_, err := person.EncodeCode(code)

	require.ErrorContains(t, err, "encode a pairing code")
}

func TestATextThatIsNoCodeIsRefusedWithoutBeingQuoted(t *testing.T) {
	text, err := person.EncodeCode(pairingCode())
	require.NoError(t, err)
	encoded := strings.TrimPrefix(text, person.CodePrefix)

	for _, wrong := range []string{
		"",
		encoded,
		"remember2:" + encoded,
		person.CodePrefix + encoded + "==",
		person.CodePrefix + "+/" + encoded,
		person.CodePrefix + base64.RawURLEncoding.EncodeToString([]byte{0xff, 0xff}),
	} {
		_, err := person.DecodeCode(wrong)
		require.ErrorIs(t, err, person.ErrInvalidCode, wrong)
		if wrong != "" {
			assert.NotContains(t, err.Error(), encoded[:10])
		}
	}
}
