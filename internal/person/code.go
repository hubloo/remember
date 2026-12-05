package person

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// CodePrefix starts the text of every pairing code, and names the version of its format.
const CodePrefix = "remember1:"

// ErrInvalidCode is returned for a text that is not a pairing code. It never quotes the text, which
// may be a code all the same.
var ErrInvalidCode = errors.New("INVALID_CODE")

// EncodeCode returns the text of code: CodePrefix then the base64url, without padding, of the
// message, one word to copy and paste whole.
func EncodeCode(code *rememberv1.PairingCode) (string, error) {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(code)
	if err != nil {
		return "", fmt.Errorf("encode a pairing code: %w", err)
	}
	return CodePrefix + base64.RawURLEncoding.EncodeToString(data), nil
}

// DecodeCode returns the PairingCode the text of a code carries, without the white space around
// it: ErrInvalidCode for a text EncodeCode did not write.
func DecodeCode(text string) (*rememberv1.PairingCode, error) {
	encoded, ok := strings.CutPrefix(strings.TrimSpace(text), CodePrefix)
	if !ok {
		return nil, fmt.Errorf("%w: a pairing code starts with %s", ErrInvalidCode, CodePrefix)
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: a pairing code is base64url after %s", ErrInvalidCode, CodePrefix)
	}
	code := &rememberv1.PairingCode{}
	if err := proto.Unmarshal(data, code); err != nil {
		return nil, fmt.Errorf("%w: the pairing code is damaged", ErrInvalidCode)
	}
	return code, nil
}
