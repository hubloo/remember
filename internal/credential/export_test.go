package credential

import (
	"time"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/secret"
)

// NewKeeperAt is NewKeeper on the clock now.
func NewKeeperAt(rows Repository, sealer secret.Sealer, releaser jobs.Releaser, resolver Resolver, now func() time.Time) Keeper {
	return newKeeper(rows, sealer, releaser, resolver, now)
}

// NewSourceAt is NewSource on the clock now.
func NewSourceAt(rows Repository, sealer secret.Sealer, resolver Resolver, now func() time.Time) Source {
	return newSource(rows, sealer, resolver, now)
}

// ResolveTimeout exposes the bound of the resolution of the host of a base URL.
const ResolveTimeout = resolveTimeout

// Seal returns the seal of k as read, which tells it from the credentials given since.
func (k Kept) Seal() []byte { return k.sealed }
