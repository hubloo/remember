package credential_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/credential/credentialtest"
	"github.com/hubloo/remember/internal/store"
)

// fakeRows is a Repository held in memory, which fails every call while fail is set.
type fakeRows struct {
	mu   sync.Mutex
	rows map[int64]map[string]credential.Row
	fail error
	// removed are the machines removed, whose rows it refuses.
	removed map[int64]bool
}

var _ credential.Repository = (*fakeRows)(nil)

func newFakeRows() *fakeRows {
	return &fakeRows{rows: map[int64]map[string]credential.Row{}, removed: map[int64]bool{}}
}

func TestFakeRowsPassTheContract(t *testing.T) {
	credentialtest.RunRepository(t, func(*testing.T) credentialtest.Subject {
		rows := newFakeRows()
		rows.removeMachine(99)
		return credentialtest.Subject{Repository: rows, People: [2]int64{1, 2}, Removed: 99}
	})
}

// removeMachine removes machine, as the server does: the rows it gave leave with it, and those it
// gives from then on are refused.
func (f *fakeRows) removeMachine(machine int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed[machine] = true
	for _, rows := range f.rows {
		for agent, r := range rows {
			if r.Machine == machine {
				delete(rows, agent)
			}
		}
	}
}

// fakeDNS is a Resolver held in memory: the addresses of each name it knows, an address resolving
// to itself, and localhost to the loopback.
type fakeDNS struct {
	mu    sync.Mutex
	names map[string][]netip.Addr
	// asked are the hosts it was asked, in order, and deadline the deadline of the last question.
	asked    []string
	deadline time.Time
	// wait has Resolve wait for the end of its context, as a DNS that does not answer.
	wait bool
}

var errNoSuchHost = errors.New("no such host")

func newFakeDNS() *fakeDNS {
	return &fakeDNS{names: map[string][]netip.Addr{
		"localhost":           {netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")},
		"gateway.example.com": {netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("2001:db8::10")},
	}}
}

func TestFakeDNSPassesTheContract(t *testing.T) {
	credentialtest.RunResolver(t, func(*testing.T) credential.Resolver { return newFakeDNS() })
}

// point has name resolve to addrs from now on.
func (d *fakeDNS) point(name string, addrs ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.names[name] = nil
	for _, a := range addrs {
		d.names[name] = append(d.names[name], netip.MustParseAddr(a))
	}
}

func (d *fakeDNS) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	d.mu.Lock()
	d.asked = append(d.asked, host)
	d.deadline, _ = ctx.Deadline()
	wait := d.wait
	addrs, known := d.names[host]
	d.mu.Unlock()
	if wait {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr}, nil
	}
	if !known {
		return nil, errNoSuchHost
	}
	return slices.Clone(addrs), nil
}

// lastDeadline returns the deadline of the last question, and false for none.
func (d *fakeDNS) lastDeadline() (time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deadline, !d.deadline.IsZero()
}

// questions returns the hosts it was asked, in order.
func (d *fakeDNS) questions() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.asked)
}

// failWith has every call fail with err from now on, or none for nil.
func (f *fakeRows) failWith(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

// enter locks the rows for a call, or returns why the call fails, the rows unlocked.
func (f *fakeRows) enter(ctx context.Context) error {
	if err := store.Outside(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	if f.fail != nil {
		f.mu.Unlock()
		return f.fail
	}
	return nil
}

func (f *fakeRows) Get(ctx context.Context, person int64, agent string) (credential.Row, bool, error) {
	if err := f.enter(ctx); err != nil {
		return credential.Row{}, false, err
	}
	defer f.mu.Unlock()
	r, ok := f.rows[person][agent]
	return r, ok, nil
}

func (f *fakeRows) List(ctx context.Context, person int64) ([]credential.Row, error) {
	if err := f.enter(ctx); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	var all []credential.Row
	for _, r := range f.rows[person] {
		all = append(all, r)
	}
	slices.SortFunc(all, func(a, b credential.Row) int { return cmp.Compare(a.Agent, b.Agent) })
	return all, nil
}

func (f *fakeRows) Put(ctx context.Context, person int64, r credential.Row) error {
	if err := f.enter(ctx); err != nil {
		return err
	}
	defer f.mu.Unlock()
	if f.removed[r.Machine] {
		return credential.ErrMachineRemoved
	}
	if f.rows[person] == nil {
		f.rows[person] = map[string]credential.Row{}
	}
	f.rows[person][r.Agent] = r
	return nil
}

func (f *fakeRows) Delete(ctx context.Context, person int64, agent string) (bool, error) {
	if err := f.enter(ctx); err != nil {
		return false, err
	}
	defer f.mu.Unlock()
	_, ok := f.rows[person][agent]
	delete(f.rows[person], agent)
	return ok, nil
}

func (f *fakeRows) Fail(ctx context.Context, person int64, agent string, sealed []byte, why credential.Failure, began, at time.Time) (bool, error) {
	return f.change(ctx, person, agent, sealed, func(r *credential.Row) bool {
		if r.Failures > 0 && !r.FailedAt.Before(began) {
			return false
		}
		r.FailedAt, r.Failure, r.Failures = at, why, r.Failures+1
		return true
	})
}

func (f *fakeRows) Clear(ctx context.Context, person int64, agent string, sealed []byte) (bool, error) {
	return f.change(ctx, person, agent, sealed, func(r *credential.Row) bool {
		if r.Failures == 0 {
			return false
		}
		r.FailedAt, r.Failure, r.Failures = time.Time{}, "", 0
		return true
	})
}

// change applies fn to the row of person for agent whose seal is sealed, and tells whether it
// changed it.
func (f *fakeRows) change(ctx context.Context, person int64, agent string, sealed []byte, fn func(*credential.Row) bool) (bool, error) {
	if err := f.enter(ctx); err != nil {
		return false, err
	}
	defer f.mu.Unlock()
	r, ok := f.rows[person][agent]
	if !ok || !bytes.Equal(r.Sealed, sealed) || !fn(&r) {
		return false, nil
	}
	f.rows[person][agent] = r
	return true, nil
}

// row returns the row of someone for claude-code; the zero Row for none.
func (f *fakeRows) row() credential.Row {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[someone][credential.ClaudeCode]
}

// releases records the people whose work held was released, in order.
type releases struct {
	mu     sync.Mutex
	people []int64
}

func (r *releases) ReleaseHeld(person int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.people = append(r.people, person)
}

// count returns how many releases there were, each of someone, the person of the tests, or -1
// when one released another person.
func (r *releases) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, person := range r.people {
		if person != someone {
			return -1
		}
	}
	return len(r.people)
}
