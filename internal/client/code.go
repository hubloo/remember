package client

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// CodePrefix starts the text of every pairing code, and names the version of its format.
const CodePrefix = "remember1:"

// SecretSize is the size of the secret of a pairing code, in bytes.
const SecretSize = 32

// ErrInvalidCode is returned for a text that is not a pairing code. It never quotes the text: a
// code is a secret, and a secret given in the wrong place is one all the same.
var ErrInvalidCode = errors.New("INVALID_PAIRING_CODE")

// ParseCode returns what the text of a pairing code carries: CodePrefix, then the base64url,
// without padding, of a PairingCode, the white space around it left out. It refuses a code without
// the address of its server, the identifier and the secret of the code, or, in mtls, the key of
// the server to pin.
func ParseCode(text string) (*rememberv1.PairingCode, error) {
	encoded, ok := strings.CutPrefix(strings.TrimSpace(text), CodePrefix)
	if !ok {
		return nil, fmt.Errorf("%w: a pairing code starts with %s", ErrInvalidCode, CodePrefix)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: a pairing code is %s followed by base64url without padding", ErrInvalidCode, CodePrefix)
	}
	code := &rememberv1.PairingCode{}
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, code); err != nil {
		return nil, fmt.Errorf("%w: the code holds no pairing code", ErrInvalidCode)
	}
	if err := checkServer(code.GetAddress()); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCode, err)
	}
	switch {
	case code.GetCodeId() == "":
		return nil, fmt.Errorf("%w: the code has no identifier", ErrInvalidCode)
	case len(code.GetSecret()) != SecretSize:
		return nil, fmt.Errorf("%w: the secret of the code is not %d bytes", ErrInvalidCode, SecretSize)
	case code.GetMode() == rememberv1.NetworkMode_NETWORK_MODE_MTLS:
		if _, err := transport.ParseFingerprint(code.GetServerKeyId()); err != nil {
			return nil, fmt.Errorf("%w: the code pins no key of the server", ErrInvalidCode)
		}
	}
	return code, nil
}
