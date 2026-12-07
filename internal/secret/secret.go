// Package secret keeps the keys of the providers the server runs its models through: each given
// once, kept sealed on the server, and read by the model alone (docs/conventions/config.md).
package secret

import (
	"context"
	"errors"
)

var (
	// ErrInvalidProvider is returned for a name that cannot name a provider (CheckProvider).
	ErrInvalidProvider = errors.New("INVALID_PROVIDER")
	// ErrEmptyKey is returned when the key to keep is empty, or white space alone.
	ErrEmptyKey = errors.New("EMPTY_KEY")
	// ErrInvalidKey is returned when the key to keep is no key of a provider (CheckKey).
	ErrInvalidKey = errors.New("INVALID_KEY")
	// ErrUnsealable is returned when a kept key does not open: damaged, sealed under another key of
	// the server, or moved from the name of another provider.
	ErrUnsealable = errors.New("UNSEALABLE")
	// ErrServerKeyExposed is returned when the key of the server is open to others than its owner.
	ErrServerKeyExposed = errors.New("SERVER_KEY_EXPOSED")
	// ErrInvalidServerKey is returned when the key of the server is no key of 256 bits.
	ErrInvalidServerKey = errors.New("INVALID_SERVER_KEY")
)

// Reader reads the key of a provider: what Keys does for the model, the one reader of the keys,
// which needs nothing else of them.
type Reader interface {
	// Key returns the key of provider, and false when none is kept for it.
	Key(ctx context.Context, provider string) (string, bool, error)
}

// Keys keeps the keys of the providers, each under the name of its provider: sealed files today,
// the keychain later. A key is never logged, never written in clear, and returned to the model
// alone.
type Keys interface {
	Reader
	// Set keeps key as the key of provider, in place of the one kept before.
	Set(ctx context.Context, provider, key string) error
	// Remove forgets the key of provider, and returns false when none was kept.
	Remove(ctx context.Context, provider string) (bool, error)
}

// Sealer seals the secrets the server keeps in its database, such as the credentials the people
// give it, under the key of the server: a seal opens only under the same key of the server, and
// only with the additional data it was sealed with, which binds it to what and whom it is for. It
// never opens as the key of a provider, nor a key of a provider through it.
type Sealer interface {
	// Seal returns plaintext sealed, bound to additionalData. Each seal draws a nonce of its own:
	// the same plaintext sealed twice gives two seals.
	Seal(ctx context.Context, plaintext, additionalData []byte) ([]byte, error)
	// Open returns what sealed holds, or ErrUnsealable when it does not open with additionalData
	// under the key of the server: damaged, sealed under another key, or bound to something else.
	Open(ctx context.Context, sealed, additionalData []byte) ([]byte, error)
}
