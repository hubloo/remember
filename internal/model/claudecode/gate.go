package claudecode

import (
	"crypto/sha256"
	"sync"
	"time"

	"github.com/hubloo/remember/internal/credential"
)

// fingerprint tells a key of the provider from another without keeping it: the gate opens when
// the key changes.
type fingerprint [sha256.Size]byte

// fingerprintOf returns the fingerprint of key, the empty key standing for the login of the account.
func fingerprintOf(key string) fingerprint {
	return sha256.Sum256([]byte(key))
}

// gate holds the calls of a model with the server's own credentials once they failed, as the
// source of the credentials holds those of a person: for a while that grows with each failure in a
// row (credential.HoldFor), the calls fail at once without running claude, and the work that made
// them waits item by item, while the work of the people who gave their own credentials goes on. The
// failure of a call that began before the last failure is not counted: the hold covers the calls
// already running, which would each make it longer. A call that works opens it, and so does a key
// of the provider changed since the failures. It lives in memory: a restart tries the credentials
// again.
type gate struct {
	mu       sync.Mutex
	failures int
	at       time.Time
	why      credential.Failure
	key      fingerprint
}

// held returns why the calls with the key of fingerprint key wait at now, and since when; false
// when they may run.
func (g *gate) held(key fingerprint, now time.Time) (credential.Failure, time.Time, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failures == 0 || g.key != key || !now.Before(g.at.Add(credential.HoldFor(g.failures))) {
		return "", time.Time{}, false
	}
	return g.why, g.at, true
}

// failed records a failure for why at now of a call with the key of fingerprint key that began at
// began, and returns until when the calls with it wait, and false when it counted nothing: the
// call began before the last failure.
func (g *gate) failed(key fingerprint, why credential.Failure, began, now time.Time) (time.Time, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.key != key:
		g.key, g.failures = key, 0
	case g.failures > 0 && !g.at.Before(began):
		return g.at.Add(credential.HoldFor(g.failures)), false
	}
	g.failures++
	g.at, g.why = now, why
	return now.Add(credential.HoldFor(g.failures)), true
}

// worked forgets the failures of the calls with the key of fingerprint key.
func (g *gate) worked(key fingerprint) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.key == key {
		g.failures = 0
	}
}
