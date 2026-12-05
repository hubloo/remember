package transport

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// ErrInvalidFingerprint is returned when a text is not a fingerprint.
var ErrInvalidFingerprint = errors.New("INVALID_FINGERPRINT")

// Fingerprint is the SHA-256 of the DER of the SubjectPublicKeyInfo of a key: what a machine pins
// of the server at pairing, and a pairing code carries.
type Fingerprint [sha256.Size]byte

// FingerprintOf returns the fingerprint of publicKey, the DER of a SubjectPublicKeyInfo.
func FingerprintOf(publicKey []byte) Fingerprint {
	return sha256.Sum256(publicKey)
}

// String returns the fingerprint in base64url without padding, as a code or a file carries it.
func (f Fingerprint) String() string {
	return base64.RawURLEncoding.EncodeToString(f[:])
}

// ParseFingerprint returns the fingerprint String wrote as text, or ErrInvalidFingerprint, which
// never quotes the text: it may be a code given in the wrong place.
func ParseFingerprint(text string) (Fingerprint, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != sha256.Size {
		return Fingerprint{}, ErrInvalidFingerprint
	}
	return Fingerprint(raw), nil
}
