package secret

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxKeySize is the size of the longest key kept, in bytes: far past the keys of the providers,
// it bounds what is read and sealed for one.
const MaxKeySize = 4096

// providerName is what names a provider: the name of its file too, so that two names never share
// one on a file system blind to case.
var providerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// CheckProvider returns ErrInvalidProvider when name cannot name a provider: anything but lowercase
// letters, digits, '-' and '_', a letter or a digit first, 64 at most. The error leaves the name
// out, for a key given in its place must not reach a log.
func CheckProvider(name string) error {
	if !providerName.MatchString(name) {
		return fmt.Errorf("the name of a provider is lowercase letters, digits, - and _, a letter or a digit first, 64 at most: %w", ErrInvalidProvider)
	}
	return nil
}

// CheckKey returns ErrEmptyKey for an empty key, and ErrInvalidKey for one longer than MaxKeySize,
// not UTF-8, or holding white space or a control character, which no key of a provider holds: a
// key is kept as it is given, so whatever surrounds it is trimmed before (ReadKey). The errors leave
// the key out.
func CheckKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("no key given: %w", ErrEmptyKey)
	}
	if len(key) > MaxKeySize {
		return fmt.Errorf("a key of %d bytes, past the %d of the longest kept: %w", len(key), MaxKeySize, ErrInvalidKey)
	}
	if !utf8.ValidString(key) {
		return fmt.Errorf("a key that is not text: %w", ErrInvalidKey)
	}
	if strings.ContainsFunc(key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("a key holding white space or a control character: %w", ErrInvalidKey)
	}
	return nil
}
