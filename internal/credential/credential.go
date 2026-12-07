// Package credential keeps the credentials the people give the server for the work it does for
// them (docs/conventions/config.md): a key and a base URL per type of agent, sealed under the key
// of the server, each from the machine that gave them. The calls of a model made for the work of a
// person run with their credentials when they gave some, and never with the server's own then; a
// failure of their credentials holds the work of that person alone, until the credentials work
// again or the person gives them again.
package credential

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

var (
	// ErrUnknownAgent is returned for a type of agent the server takes no credentials of.
	ErrUnknownAgent = errors.New("UNKNOWN_AGENT")
	// ErrInvalidBaseURL is returned for a base URL that is no http or https URL with a host, or one
	// longer than MaxBaseURLSize.
	ErrInvalidBaseURL = errors.New("INVALID_BASE_URL")
	// ErrBaseURLInClear is returned for a base URL in plain http, where the key would travel in
	// clear.
	ErrBaseURLInClear = errors.New("BASE_URL_IN_CLEAR")
	// ErrBaseURLRefused is returned for a base URL whose host is an address of the server's own
	// networks, which the claude of the server would reach for a person (CheckBaseURL).
	ErrBaseURLRefused = errors.New("BASE_URL_REFUSED")
	// ErrBaseURLUnresolved is returned for a base URL whose host the server cannot resolve within
	// a few seconds.
	ErrBaseURLUnresolved = errors.New("BASE_URL_UNRESOLVED")
	// ErrMachineRemoved is returned for credentials given by a machine the server removed: its
	// requests are refused from then on, and what it gives is not kept.
	ErrMachineRemoved = errors.New("MACHINE_REMOVED")
)

// ClaudeCode is the agent whose credentials the server takes, as Remember names it: the provider
// of type claude-code runs its models with them.
const ClaudeCode = "claude-code"

// Agents returns the types of agent the server takes credentials of, in order.
func Agents() []string {
	return []string{ClaudeCode}
}

// Failure is why the credentials of a person fail, a code that never changes: the API and status
// --json name it.
type Failure string

const (
	// FailureRefused is a provider that refused the key or the account, no credit left included.
	FailureRefused Failure = "REFUSED"
	// FailureUnreachable is an API that cannot be reached at the base URL: a connection refused, a
	// proxy that refuses, a certificate not trusted.
	FailureUnreachable Failure = "UNREACHABLE"
	// FailureModelNotFound is an API that does not know the model at the base URL.
	FailureModelNotFound Failure = "MODEL_NOT_FOUND"
	// FailureTimeout is an API that gave no answer within the deadline of the call: one that hangs
	// would hold, at each call, a place of the model that the work of the others waits for.
	FailureTimeout Failure = "TIMEOUT"
	// FailureUnsealable is credentials that no longer open under the key of the server.
	FailureUnsealable Failure = "UNSEALABLE"
	// FailureUnresolved is a base URL whose host no longer resolves.
	FailureUnresolved Failure = "UNRESOLVED"
	// FailureBaseURLRefused is a base URL the server no longer sends a key to: its host resolves to
	// an address of the networks of the server, or it no longer passes CheckBaseURL.
	FailureBaseURLRefused Failure = "BASE_URL_REFUSED"
)

// Credentials are what a person gives for the agent of a type: the key its provider takes, and the
// address of its API.
type Credentials struct {
	// Key is the key the provider takes: for claude-code, an API key.
	Key string
	// BaseURL is the address of the API the key is for; empty for the default of the agent, never
	// the base URL the configuration gives the provider, which goes with the server's own key.
	BaseURL string
}

// Kept are the credentials a person gave, as the model runs with them.
type Kept struct {
	Credentials
	// SetAt is when the person gave them.
	SetAt time.Time
	// FailedAt is when they last failed, and Failure why; zero when they have not failed since they
	// were given or since they last worked.
	FailedAt time.Time
	Failure  Failure
	// Held tells that they failed lately: the work of the person waits, without opening them nor
	// asking the provider with them, for a while that grows with each failure in a row. Credentials
	// held are not opened: Credentials is empty.
	Held bool
	// sealed is the seal of the credentials as read, which tells them from any given since.
	sealed []byte
	// read is when the source read them, at the start of the call that runs with them.
	read time.Time
}

// Status is where the credentials of a person for the agent of a type stand, without their key.
type Status struct {
	// Agent is the type of the agent.
	Agent string
	// Own tells that the person gave their own credentials; the work of the person runs with the
	// server's own otherwise.
	Own bool
	// SetAt is when the person gave them; zero without their own.
	SetAt time.Time
	// Host is the host of their base URL, empty for the default of the agent or without their own.
	Host string
	// FailedAt is when they last failed, and Failure why; zero when they have not failed since they
	// were given or since they last worked. Credentials that no longer open fail with
	// FailureUnsealable, even before a call met them.
	FailedAt time.Time
	Failure  Failure
}

// Keeper keeps the credentials of the people for the API: each request sets, removes or lists the
// credentials of the person it acts for. A key is never logged, never written in clear, and never
// returned.
type Keeper interface {
	// Set keeps c as the credentials of person for agent, given by machine, in place of those kept
	// before, and returns whether they changed: credentials the same as those kept, from the same
	// machine, are not written again. Credentials given, new or the same, forget the failures of
	// those kept, and the work of person their failures held runs at once. It refuses an agent
	// Agents does not name (ErrUnknownAgent), an empty key (secret.ErrEmptyKey), a key that is no
	// key (secret.ErrInvalidKey), a base URL CheckBaseURL refuses, one whose host does not resolve
	// (ErrBaseURLUnresolved) or resolves to an address of the server's networks
	// (ErrBaseURLRefused), each error without the key nor the base URL, and credentials whose
	// machine the server removed while they were given (ErrMachineRemoved).
	Set(ctx context.Context, person, machine int64, agent string, c Credentials) (bool, error)
	// Remove forgets the credentials of person for agent, whose work goes back to the server's own
	// credentials and runs at once, and returns false when none were kept. It refuses an agent
	// Agents does not name (ErrUnknownAgent).
	Remove(ctx context.Context, person int64, agent string) (bool, error)
	// List returns where the credentials of person stand for each agent Agents names, in its order.
	List(ctx context.Context, person int64) ([]Status, error)
}

// Source gives the model the credentials of the people, and hears what came of them.
type Source interface {
	// For returns the credentials person gave for agent, and false when they gave none: their work
	// runs with the server's own credentials then. A person of id zero is the work of no person,
	// which has none. Credentials held (Kept.Held) come unopened. Credentials that do not open
	// under the key of the server fail with secret.ErrUnsealable, with the Kept that Failed records:
	// they are given again.
	For(ctx context.Context, person int64, agent string) (Kept, bool, error)
	// Failed records that k, which For returned for person and agent, failed for why, so that the
	// work of the person waits before it tries them again, for a while that grows with each failure
	// in a row; credentials given or removed since change nothing. The failure of a call that began
	// before the last failure of k is not counted: the hold that failure began covers the calls
	// already running, which would each make it longer.
	Failed(ctx context.Context, person int64, agent string, k Kept, why Failure) error
	// Worked records that the provider took k, which For returned for person and agent, failing
	// before: their failures are forgotten.
	Worked(ctx context.Context, person int64, agent string, k Kept) error
	// Check returns why the model must not send k to its base URL now, nil when it may: a base URL
	// CheckBaseURL refuses, or a host that resolves to an address of the server's networks
	// (ErrBaseURLRefused); a host that does not resolve (ErrBaseURLUnresolved). The model checks
	// before each call, and records either as a failure: a name may resolve elsewhere since the
	// credentials were given.
	Check(ctx context.Context, k Kept) error
}

// Resolver resolves the host of a base URL into its addresses, so that the server never sends the
// key of a person to an address of its own networks.
type Resolver interface {
	// Resolve returns the addresses of host, a name of the DNS or an address, each IPv4 address as
	// one (never in an IPv6 address), and fails for a host that resolves to none.
	Resolve(ctx context.Context, host string) ([]netip.Addr, error)
}

// Row is the credentials of a person for the agent of a type as the Repository keeps them: sealed.
type Row struct {
	// Agent is the type of the agent.
	Agent string
	// Machine is the machine that gave them, whose removal forgets them.
	Machine int64
	// Sealed is the credentials, sealed under the key of the server and bound to the person and
	// the agent. Each sealing draws a nonce of its own, so that it tells the credentials of one
	// setting from those of any other.
	Sealed []byte
	// SetAt is when the person gave them.
	SetAt time.Time
	// FailedAt is when they last failed, and Failure why; zero when they have not failed since they
	// were given or since they last worked.
	FailedAt time.Time
	Failure  Failure
	// Failures is how many times in a row they failed.
	Failures int
}

// Repository keeps the rows of the credentials of the people, one per person and agent, every
// query scoped to one person. It runs outside units of work: each write stands alone. The row
// leaves with the machine that gave it, removed.
type Repository interface {
	// Get returns the row of person for agent, and false when they hold none.
	Get(ctx context.Context, person int64, agent string) (Row, bool, error)
	// List returns the rows of person, in the order of their agents.
	List(ctx context.Context, person int64) ([]Row, error)
	// Put keeps r as the row of person for its agent, in place of the one kept before. It refuses a
	// row whose machine the server removed (ErrMachineRemoved), in the statement that writes it: a
	// row given while its machine was removed never outlives it.
	Put(ctx context.Context, person int64, r Row) error
	// Delete removes the row of person for agent, and returns false when they held none.
	Delete(ctx context.Context, person int64, agent string) (bool, error)
	// Fail records a failure for why at at, of a call that began at began, of the row of person for
	// agent whose seal is sealed: its time, its reason, and one more failure in a row. It returns
	// false, recording nothing, when the row is gone, was replaced since, or failed last at began or
	// after: the hold of that failure covers the calls that began before it.
	Fail(ctx context.Context, person int64, agent string, sealed []byte, why Failure, began, at time.Time) (bool, error)
	// Clear forgets the failures of the row of person for agent whose seal is sealed, and returns
	// false, clearing nothing, when the row is gone, was replaced since, or held no failure.
	Clear(ctx context.Context, person int64, agent string, sealed []byte) (bool, error)
}
