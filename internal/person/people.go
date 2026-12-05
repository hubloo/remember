package person

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/transport"
)

// People is the people domain as the server assembles it.
type People interface {
	// Local returns the server's own machine and its owner, the person the server makes for its
	// account at its first start, as the transports ask for it (transport.Machines).
	Local(ctx context.Context) (transport.Machine, error)
	// EnsureOwner makes the owner, a person named after the account of the server, and the server's
	// own machine, unless the server made them already: the server calls it as it starts, once its
	// database is migrated. Until then, Local answers ErrNoOwner.
	EnsureOwner(ctx context.Context) error
}

// Owner is the account the server runs under, which the server makes its owner at its first start.
type Owner struct {
	// Name is the name of the account, which names the owner (CheckName).
	Name string
	// Machine is the name of the server's own machine: the name of its host (CheckMachineName).
	Machine string
}

// Options are what the people need beyond their repositories.
type Options struct {
	// Owner is the account the server runs under.
	Owner Owner
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

type people struct {
	repos Repositories
	opts  Options
	log   zerolog.Logger
	// local is the server's own machine once found, which never changes: every request of the
	// Unix socket asks for it.
	local atomic.Pointer[transport.Machine]
}

// New returns the People kept in repos. It logs what changes, never a key nor a code.
func New(repos Repositories, opts Options, log zerolog.Logger) People {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &people{repos: repos, opts: opts, log: log}
}

// now returns the time of the clock, in UTC.
func (p *people) now() time.Time {
	return p.opts.Now().UTC()
}
