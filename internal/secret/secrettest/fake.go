package secrettest

import (
	"context"
	"fmt"
	"maps"
	"sync"

	"github.com/hubloo/remember/internal/secret"
)

// Fake is Keys held in memory, for the tests of what reads or keeps the keys of the providers: it
// refuses what every Keys refuses, and keeps nothing past its test.
type Fake struct {
	mu   sync.Mutex
	keys map[string]string
}

var _ secret.Keys = (*Fake)(nil)

// NewFake returns a Fake that holds keys, each the key of the provider it is under. It panics on a
// provider or a key that Set would refuse, a mistake of the test that seeds it.
func NewFake(keys map[string]string) *Fake {
	for provider, key := range keys {
		if err := secret.CheckProvider(provider); err != nil {
			panic(fmt.Sprintf("secrettest: a seed of NewFake: %v", err))
		}
		if err := secret.CheckKey(key); err != nil {
			panic(fmt.Sprintf("secrettest: the seed of NewFake for %s: %v", provider, err))
		}
	}
	held := maps.Clone(keys)
	if held == nil {
		held = map[string]string{}
	}
	return &Fake{keys: held}
}

// Key returns the key held for provider, and false when none is.
func (f *Fake) Key(_ context.Context, provider string) (string, bool, error) {
	if err := secret.CheckProvider(provider); err != nil {
		return "", false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.keys[provider]
	return key, ok, nil
}

// Set holds key as the key of provider.
func (f *Fake) Set(_ context.Context, provider, key string) error {
	if err := secret.CheckProvider(provider); err != nil {
		return err
	}
	if err := secret.CheckKey(key); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[provider] = key
	return nil
}

// Remove forgets the key of provider, and returns false when none was held.
func (f *Fake) Remove(_ context.Context, provider string) (bool, error) {
	if err := secret.CheckProvider(provider); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.keys[provider]
	delete(f.keys, provider)
	return ok, nil
}
