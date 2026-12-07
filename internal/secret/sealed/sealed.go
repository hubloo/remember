// Package sealed keeps the keys of the providers sealed under the key of the server: AES-256-GCM,
// each in a file of its own that only its owner reads, under the name of its provider, which the
// seal binds. It seals the secrets the server keeps in its database under the same key, as the
// Sealer.
package sealed

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/secret"
)

// purpose opens the additional data of every key sealed here, so that bytes the key of the server
// sealed for another purpose never open as the key of a provider.
const purpose = "remember-provider-key-v1:"

// sealerPurpose opens the additional data of every seal of the Sealer, so that a seal of the
// database never opens as the key of a provider, nor the key of a provider through the Sealer,
// whatever additional data its caller gives.
const sealerPurpose = "remember-sealed-v1:"

// overhead is what a seal adds to a key: the random nonce cipher.NewGCMWithRandomNonce writes
// before it, and the tag of GCM after it.
const overhead = 12 + 16

// Paths are where the sealed keys live: server/key and server/secrets/ of the home folder.
type Paths struct {
	// Key is the file of the key of the server, made on first use.
	Key string
	// Secrets is the folder of the sealed keys, one file per provider, made on the first key set.
	Secrets string
}

type sealed struct {
	paths Paths

	// mu guards aead, made from the key of the server by the first call that needs it and kept for
	// the life of the process, so that the key itself is held nowhere else.
	mu   sync.Mutex
	aead cipher.AEAD
}

// New returns the Keys sealed in paths.Secrets under the key of the server in paths.Key, which the
// first key set or read makes when it does not exist yet. Both paths are absolute: a relative one
// would put the keys wherever the process happens to run.
func New(paths Paths) (secret.Keys, error) {
	s, err := newSealed(paths)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// NewSealer returns the Sealer under the key of the server in paths.Key, which the first seal or
// opening makes when it does not exist yet, as New does.
func NewSealer(paths Paths) (secret.Sealer, error) {
	s, err := newSealed(paths)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func newSealed(paths Paths) (*sealed, error) {
	if !filepath.IsAbs(paths.Key) || !filepath.IsAbs(paths.Secrets) {
		return nil, fmt.Errorf("the key of the server (%q) and the folder of the keys (%q) need absolute paths", paths.Key, paths.Secrets)
	}
	return &sealed{paths: paths}, nil
}

func (s *sealed) Key(_ context.Context, provider string) (string, bool, error) {
	if err := secret.CheckProvider(provider); err != nil {
		return "", false, err
	}
	data, err := s.read(provider)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	aead, err := s.cipher()
	if err != nil {
		return "", false, err
	}
	key, err := aead.Open(nil, nil, data, additionalData(provider))
	if err != nil {
		return "", false, fmt.Errorf("the key of the provider %s, in %s, does not open: give it again: %w", provider, s.path(provider), secret.ErrUnsealable)
	}
	defer clear(key)
	return string(key), true, nil
}

func (s *sealed) Set(_ context.Context, provider, key string) error {
	if err := secret.CheckProvider(provider); err != nil {
		return err
	}
	if err := secret.CheckKey(key); err != nil {
		return err
	}
	aead, err := s.cipher()
	if err != nil {
		return err
	}
	if err := makeDir(s.paths.Secrets); err != nil {
		return err
	}
	plaintext := []byte(key)
	defer clear(plaintext)
	sealedKey := aead.Seal(nil, nil, plaintext, additionalData(provider)) //nolint:gosec // given nil, NewGCMWithRandomNonce draws the nonce
	tmp, err := writeTemp(s.paths.Secrets, provider, sealedKey)
	if err != nil {
		return fmt.Errorf("seal the key of the provider %s: %w", provider, err)
	}
	if err := os.Rename(tmp, s.path(provider)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store the key of the provider %s: %w", provider, err)
	}
	return syncDir(s.paths.Secrets)
}

func (s *sealed) Remove(_ context.Context, provider string) (bool, error) {
	if err := secret.CheckProvider(provider); err != nil {
		return false, err
	}
	err := os.Remove(s.path(provider))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove the key of the provider %s: %w", provider, err)
	}
	return true, syncDir(s.paths.Secrets)
}

func (s *sealed) Seal(_ context.Context, plaintext, additionalData []byte) ([]byte, error) {
	aead, err := s.cipher()
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, plaintext, sealerData(additionalData)), nil //nolint:gosec // given nil, NewGCMWithRandomNonce draws the nonce
}

func (s *sealed) Open(_ context.Context, sealedData, additionalData []byte) ([]byte, error) {
	aead, err := s.cipher()
	if err != nil {
		return nil, err
	}
	plaintext, err := aead.Open(nil, nil, sealedData, sealerData(additionalData))
	if err != nil {
		return nil, fmt.Errorf("a seal that does not open under the key of the server: %w", secret.ErrUnsealable)
	}
	return plaintext, nil
}

// read reads the sealed key of provider, no further than the seal of the longest key: a longer
// file does not open.
func (s *sealed) read(provider string) ([]byte, error) {
	f, err := os.Open(s.path(provider)) //nolint:gosec // a folder of the configuration, a name CheckProvider took
	if err != nil {
		return nil, fmt.Errorf("open the key of the provider %s: %w", provider, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, secret.MaxKeySize+overhead+1))
	if err != nil {
		return nil, fmt.Errorf("read the key of the provider %s: %w", provider, err)
	}
	return data, nil
}

// start sweeps what a making of the key of the server left, then reads or makes the key, so that
// the server stops at its start on a key it cannot read. A key made while keys of providers are
// sealed means the one they were sealed under is gone: they no longer open, which log is told,
// without a word of them but their count.
func (s *sealed) start(log zerolog.Logger) error {
	if err := sweepServerKey(s.paths.Key); err != nil {
		return err
	}
	_, made, err := s.load()
	if err != nil || !made {
		return err
	}
	sealedKeys, err := s.countSealed()
	if err != nil {
		return err
	}
	if sealedKeys > 0 {
		log.Warn().Str("key", s.paths.Key).Str("secrets", s.paths.Secrets).Int("sealed", sealedKeys).
			Msg("made a new key of the server while keys of providers are sealed under another: they no longer open; restore the key of the server, or give them again")
	}
	return nil
}

// countSealed counts the sealed keys of the providers, leaving out what a key set left.
func (s *sealed) countSealed() (int, error) {
	entries, err := os.ReadDir(s.paths.Secrets)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("list the keys of the providers: %w", err)
	}
	count := 0
	for _, entry := range entries {
		if entry.Type().IsRegular() && secret.CheckProvider(entry.Name()) == nil {
			count++
		}
	}
	return count, nil
}

// cipher returns the AEAD of the key of the server, read or made once.
func (s *sealed) cipher() (cipher.AEAD, error) {
	aead, _, err := s.load()
	return aead, err
}

// load returns the AEAD of the key of the server, read or made by the first call, and reports
// whether that call made the key.
func (s *sealed) load() (cipher.AEAD, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aead != nil {
		return s.aead, false, nil
	}
	key, made, err := loadServerKey(s.paths.Key)
	if err != nil {
		return nil, false, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false, fmt.Errorf("take the key of the server: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, false, fmt.Errorf("take the key of the server: %w", err)
	}
	s.aead = aead
	return aead, made, nil
}

// path returns the file of the sealed key of provider, a name CheckProvider took.
func (s *sealed) path(provider string) string {
	return filepath.Join(s.paths.Secrets, provider)
}

// additionalData binds a seal to the name of its provider: a file moved to the name of another
// provider does not open.
func additionalData(provider string) []byte {
	return []byte(purpose + provider)
}

// sealerData is the additional data of a seal of the Sealer bound to data.
func sealerData(data []byte) []byte {
	return append([]byte(sealerPurpose), data...)
}
