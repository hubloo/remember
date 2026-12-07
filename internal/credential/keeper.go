package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/secret"
)

const (
	// firstHold is how long the work that runs with credentials waits after a first failure of
	// them before it tries them again; the wait doubles at each failure in a row, up to lastHold, as
	// an outage holds the work in the background (docs/memory.md).
	firstHold = time.Minute
	lastHold  = time.Hour
)

// HoldFor returns how long the work that runs with credentials waits after the n-th failure in a
// row of them: the credentials of a person, or those of the server, which the model holds alike.
func HoldFor(n int) time.Duration {
	wait := firstHold
	for i := 1; i < n && wait < lastHold; i++ {
		wait *= 2
	}
	return min(wait, lastHold)
}

// purpose opens the additional data of the seal of each row, which binds it to its person and its
// agent: a row moved to another person or another agent does not open.
const purpose = "person-credentials-v1:"

// additionalData binds the seal of the credentials of person for agent.
func additionalData(person int64, agent string) []byte {
	return []byte(purpose + strconv.FormatInt(person, 10) + "/" + agent)
}

// plaintext is what a row seals.
type plaintext struct {
	Key     string `json:"key"`
	BaseURL string `json:"base_url,omitempty"`
}

// seal returns c sealed for person and agent.
func seal(ctx context.Context, sealer secret.Sealer, person int64, agent string, c Credentials) ([]byte, error) {
	// Strings always encode.
	data, _ := json.Marshal(plaintext(c))
	defer clear(data)
	sealed, err := sealer.Seal(ctx, data, additionalData(person, agent))
	if err != nil {
		return nil, fmt.Errorf("seal the credentials: %w", err)
	}
	return sealed, nil
}

// open returns the credentials r seals for person.
func open(ctx context.Context, sealer secret.Sealer, person int64, r Row) (Credentials, error) {
	data, err := sealer.Open(ctx, r.Sealed, additionalData(person, r.Agent))
	defer clear(data)
	if err != nil {
		return Credentials{}, fmt.Errorf("open the credentials of %s: %w", r.Agent, err)
	}
	var p plaintext
	if json.Unmarshal(data, &p) != nil {
		return Credentials{}, fmt.Errorf("open the credentials of %s: they do not read: %w", r.Agent, secret.ErrUnsealable)
	}
	return Credentials(p), nil
}

// keeper is the Keeper of the rows of a Repository.
type keeper struct {
	rows     Repository
	sealer   secret.Sealer
	releaser jobs.Releaser
	resolver Resolver
	now      func() time.Time
}

// NewKeeper returns the Keeper of the credentials rows keeps, sealed by sealer, which has releaser
// run at once the work of a person their failures held when they give credentials, and resolver
// resolve the host of each base URL given.
func NewKeeper(rows Repository, sealer secret.Sealer, releaser jobs.Releaser, resolver Resolver) Keeper {
	return newKeeper(rows, sealer, releaser, resolver, time.Now)
}

func newKeeper(rows Repository, sealer secret.Sealer, releaser jobs.Releaser, resolver Resolver, now func() time.Time) *keeper {
	return &keeper{rows: rows, sealer: sealer, releaser: releaser, resolver: resolver, now: now}
}

func (k *keeper) Set(ctx context.Context, person, machine int64, agent string, c Credentials) (bool, error) {
	if err := CheckAgent(agent); err != nil {
		return false, err
	}
	if err := secret.CheckKey(c.Key); err != nil {
		return false, err //nolint:wrapcheck // already says what is wrong, never the key
	}
	if err := checkHost(ctx, k.resolver, c.BaseURL); err != nil {
		return false, err
	}
	before, found, err := k.rows.Get(ctx, person, agent)
	if err != nil {
		return false, fmt.Errorf("read the credentials: %w", err)
	}
	if found {
		// Credentials that no longer open are replaced, whatever they held.
		kept, err := open(ctx, k.sealer, person, before)
		switch {
		case err == nil && kept == c && before.Machine == machine:
			return false, k.again(ctx, person, before)
		case err != nil && !errors.Is(err, secret.ErrUnsealable):
			return false, err
		}
	}
	sealed, err := seal(ctx, k.sealer, person, agent, c)
	if err != nil {
		return false, err
	}
	if err := k.rows.Put(ctx, person, Row{Agent: agent, Machine: machine, Sealed: sealed, SetAt: k.now().UTC()}); err != nil {
		if errors.Is(err, ErrMachineRemoved) {
			return false, fmt.Errorf("the machine that gave the credentials was removed meanwhile: %w", ErrMachineRemoved)
		}
		return false, fmt.Errorf("keep the credentials: %w", err)
	}
	k.releaser.ReleaseHeld(person)
	return true, nil
}

// again forgets the failures of r, the credentials of person given again as they are, and runs at
// once the work of person they held: the person tells that they work again.
func (k *keeper) again(ctx context.Context, person int64, r Row) error {
	if r.Failures == 0 {
		return nil
	}
	if _, err := k.rows.Clear(ctx, person, r.Agent, r.Sealed); err != nil {
		return fmt.Errorf("forget the failures of the credentials: %w", err)
	}
	k.releaser.ReleaseHeld(person)
	return nil
}

func (k *keeper) Remove(ctx context.Context, person int64, agent string) (bool, error) {
	if err := CheckAgent(agent); err != nil {
		return false, err
	}
	removed, err := k.rows.Delete(ctx, person, agent)
	if err != nil {
		return false, fmt.Errorf("forget the credentials: %w", err)
	}
	if removed {
		// The work their failures held runs at once, with the server's own credentials.
		k.releaser.ReleaseHeld(person)
	}
	return removed, nil
}

func (k *keeper) List(ctx context.Context, person int64) ([]Status, error) {
	rows, err := k.rows.List(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("list the credentials: %w", err)
	}
	byAgent := make(map[string]Row, len(rows))
	for _, r := range rows {
		byAgent[r.Agent] = r
	}
	statuses := make([]Status, 0, len(Agents()))
	for _, agent := range Agents() {
		s := Status{Agent: agent}
		if r, ok := byAgent[agent]; ok {
			s.Own, s.SetAt, s.FailedAt, s.Failure = true, r.SetAt, r.FailedAt, r.Failure
			c, err := open(ctx, k.sealer, person, r)
			switch {
			case errors.Is(err, secret.ErrUnsealable):
				if s.Failure == "" {
					s.Failure = FailureUnsealable
				}
			case err != nil:
				return nil, fmt.Errorf("list the credentials: %w", err)
			default:
				s.Host = host(c.BaseURL)
			}
		}
		statuses = append(statuses, s)
	}
	return statuses, nil
}

// host returns the host of baseURL, which CheckBaseURL took; empty for the default of the agent.
func host(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// source is the Source of the rows of a Repository.
type source struct {
	rows     Repository
	sealer   secret.Sealer
	resolver Resolver
	now      func() time.Time
}

// NewSource returns the Source of the credentials rows keeps, sealed by sealer, which has resolver
// resolve the host of their base URL before each call.
func NewSource(rows Repository, sealer secret.Sealer, resolver Resolver) Source {
	return newSource(rows, sealer, resolver, time.Now)
}

func newSource(rows Repository, sealer secret.Sealer, resolver Resolver, now func() time.Time) *source {
	return &source{rows: rows, sealer: sealer, resolver: resolver, now: now}
}

func (s *source) For(ctx context.Context, person int64, agent string) (Kept, bool, error) {
	if person == 0 {
		return Kept{}, false, nil
	}
	read := s.now().UTC()
	r, found, err := s.rows.Get(ctx, person, agent)
	if err != nil {
		return Kept{}, false, fmt.Errorf("read the credentials: %w", err)
	}
	if !found {
		return Kept{}, false, nil
	}
	k := Kept{SetAt: r.SetAt, FailedAt: r.FailedAt, Failure: r.Failure, sealed: r.Sealed, read: read}
	if r.Failures > 0 && read.Before(r.FailedAt.Add(HoldFor(r.Failures))) {
		k.Held = true
		return k, true, nil
	}
	if k.Credentials, err = open(ctx, s.sealer, person, r); err != nil {
		return k, true, err
	}
	return k, true, nil
}

func (s *source) Failed(ctx context.Context, person int64, agent string, k Kept, why Failure) error {
	if _, err := s.rows.Fail(ctx, person, agent, k.sealed, why, k.read, s.now().UTC()); err != nil {
		return fmt.Errorf("record a failure of the credentials: %w", err)
	}
	return nil
}

func (s *source) Worked(ctx context.Context, person int64, agent string, k Kept) error {
	if _, err := s.rows.Clear(ctx, person, agent, k.sealed); err != nil {
		return fmt.Errorf("forget the failures of the credentials: %w", err)
	}
	return nil
}

func (s *source) Check(ctx context.Context, k Kept) error {
	return checkHost(ctx, s.resolver, k.BaseURL)
}
