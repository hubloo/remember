package credential_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/sealed"
)

// errClosed is the failure of a repository whose database is closed.
var errClosed = errors.New("the database is closed")

// clock is the time of a test, which moves when the test says.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock {
	return &clock{now: time.Unix(1_800_000_000, 123_456_789).UTC()}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fixture is a Keeper and a Source over the same rows, sealed under the key of a server of the
// test, on the clock of the test.
type fixture struct {
	rows     *fakeRows
	paths    sealed.Paths
	sealer   secret.Sealer
	releases *releases
	dns      *fakeDNS
	clock    *clock
	keeper   credential.Keeper
	source   credential.Source
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	server := filepath.Join(t.TempDir(), "server")
	f := &fixture{
		rows:     newFakeRows(),
		paths:    sealed.Paths{Key: filepath.Join(server, "key"), Secrets: filepath.Join(server, "secrets")},
		releases: &releases{},
		dns:      newFakeDNS(),
		clock:    newClock(),
	}
	s, err := sealed.NewSealer(f.paths)
	require.NoError(t, err)
	f.sealer = s
	f.keeper = credential.NewKeeperAt(f.rows, s, f.releases, f.dns, f.clock.Now)
	f.source = credential.NewSourceAt(f.rows, s, f.dns, f.clock.Now)
	return f
}

// mine are credentials of the tests, with a base URL of a gateway.
var mine = credential.Credentials{Key: "sk-example-0123456789", BaseURL: "https://gateway.example.com"}

// someone is the person of the tests, and laptop and desktop their machines.
const (
	someone = 3
	laptop  = 21
	desktop = 22
)

// set sets c as the credentials of someone for claude-code, from laptop.
func (f *fixture) set(t *testing.T, c credential.Credentials) {
	t.Helper()
	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, c)
	require.NoError(t, err)
	require.True(t, changed)
}

// kept returns the credentials of someone for claude-code, which they gave.
func (f *fixture) kept(t *testing.T) credential.Kept {
	t.Helper()
	k, found, err := f.source.For(t.Context(), someone, credential.ClaudeCode)
	require.NoError(t, err)
	require.True(t, found)
	return k
}

func TestSetKeepsTheCredentialsSealedForTheModel(t *testing.T) {
	f := newFixture(t)

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.True(t, changed)
	k := f.kept(t)
	assert.Equal(t, mine, k.Credentials)
	assert.Equal(t, f.clock.Now(), k.SetAt)
	assert.Zero(t, k.FailedAt)
	assert.Empty(t, k.Failure)
	assert.False(t, k.Held)
	r := f.rows.row()
	assert.Equal(t, int64(laptop), r.Machine, "the machine that gave them")
	assert.NotContains(t, string(r.Sealed), "sk-example", "the key is never in clear")
	assert.NotContains(t, string(r.Sealed), "gateway", "nor the base URL")
	assert.Equal(t, 1, f.releases.count(), "the work a refusal held runs again")
}

func TestSetWithoutABaseURLKeepsTheDefaultOfTheAgent(t *testing.T) {
	f := newFixture(t)

	f.set(t, credential.Credentials{Key: "sk-example"})

	assert.Equal(t, credential.Credentials{Key: "sk-example"}, f.kept(t).Credentials)
}

func TestSetTheSameCredentialsWritesNothing(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	before := f.rows.row()
	f.clock.advance(time.Hour)

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.False(t, changed)
	after := f.rows.row()
	assert.Equal(t, before, after)
	assert.Equal(t, 1, f.releases.count())
}

func TestSetTheSameCredentialsAgainForgetsTheirFailuresAndRunsTheWorkTheyHeld(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), credential.FailureUnreachable))
	before := f.rows.row()

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.False(t, changed, "the credentials are those kept")
	k := f.kept(t)
	assert.False(t, k.Held, "the person tells that they work again")
	assert.Zero(t, k.FailedAt)
	assert.Empty(t, k.Failure)
	assert.Equal(t, before.Sealed, f.rows.row().Sealed, "nor sealed again")
	assert.Equal(t, 2, f.releases.count(), "the work their failures held runs at once")
}

func TestSetTheSameCredentialsAgainFailsWithTheRows(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), credential.FailureRefused))
	keeper := credential.NewKeeperAt(&failingClear{fakeRows: f.rows}, f.sealer, f.releases, f.dns, f.clock.Now)

	_, err := keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.ErrorIs(t, err, errClosed)
	assert.Contains(t, err.Error(), "forget the failures of the credentials")
	assert.Equal(t, 1, f.releases.count())
}

// failingClear is rows whose clearing of failures fails.
type failingClear struct {
	*fakeRows
}

func (*failingClear) Clear(context.Context, int64, string, []byte) (bool, error) {
	return false, errClosed
}

func TestSetTheSameCredentialsFromAnotherMachineKeepsThemForThatMachine(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	before := f.rows.row()
	f.clock.advance(time.Minute)

	changed, err := f.keeper.Set(t.Context(), someone, desktop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.True(t, changed)
	after := f.rows.row()
	assert.Equal(t, int64(desktop), after.Machine, "removing the laptop no longer forgets them")
	assert.NotEqual(t, before.Sealed, after.Sealed)
	assert.Equal(t, f.clock.Now(), after.SetAt)
	assert.Equal(t, mine, f.kept(t).Credentials)
}

func TestSetNewCredentialsForgetsTheFailuresOfTheOnesBefore(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), credential.FailureRefused))
	f.clock.advance(time.Second)

	for _, c := range []credential.Credentials{
		{Key: "sk-other", BaseURL: mine.BaseURL},
		{Key: "sk-other", BaseURL: "https://203.0.113.30/v1"},
		{Key: "sk-other"},
	} {
		f.set(t, c)

		k := f.kept(t)
		assert.Equal(t, c, k.Credentials)
		assert.Zero(t, k.FailedAt)
		assert.False(t, k.Held)
		assert.Equal(t, f.clock.Now(), k.SetAt)
	}
	assert.Equal(t, 4, f.releases.count())
}

func TestSetRefusesWhatCannotServeAndKeepsTheCredentialsBefore(t *testing.T) {
	tests := []struct {
		name  string
		agent string
		c     credential.Credentials
		err   error
	}{
		{"an agent the server takes none of", "codex", mine, credential.ErrUnknownAgent},
		{"an empty key", credential.ClaudeCode, credential.Credentials{Key: " "}, secret.ErrEmptyKey},
		{"a key with a space", credential.ClaudeCode, credential.Credentials{Key: "sk-example key"}, secret.ErrInvalidKey},
		{"a key too long", credential.ClaudeCode, credential.Credentials{Key: strings.Repeat("k", secret.MaxKeySize+1)}, secret.ErrInvalidKey},
		{"a base URL of no API", credential.ClaudeCode, credential.Credentials{Key: "sk-example-other", BaseURL: "ftp://gateway.example.com"}, credential.ErrInvalidBaseURL},
		{"a base URL in clear", credential.ClaudeCode, credential.Credentials{Key: "sk-example-other", BaseURL: "http://gateway.example.com"}, credential.ErrBaseURLInClear},
		{"an address of the networks of the server", credential.ClaudeCode, credential.Credentials{Key: "sk-example-other", BaseURL: "https://10.0.0.5"}, credential.ErrBaseURLRefused},
		{"a name of the networks of the server", credential.ClaudeCode, credential.Credentials{Key: "sk-example-other", BaseURL: "https://internal.gateway.example.com"}, credential.ErrBaseURLRefused},
		{"a name that resolves to nothing", credential.ClaudeCode, credential.Credentials{Key: "sk-example-other", BaseURL: "https://nowhere.gateway.example.com"}, credential.ErrBaseURLUnresolved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.dns.point("internal.gateway.example.com", "203.0.113.20", "192.168.1.20")
			f.set(t, mine)

			changed, err := f.keeper.Set(t.Context(), someone, laptop, tt.agent, tt.c)

			require.ErrorIs(t, err, tt.err)
			assert.False(t, changed)
			assert.NotContains(t, err.Error(), "sk-example")
			assert.NotContains(t, err.Error(), "gateway")
			assert.Equal(t, mine, f.kept(t).Credentials)
			assert.Equal(t, 1, f.releases.count())
		})
	}
}

func TestSetResolvesTheHostOfTheBaseURLWithinItsBound(t *testing.T) {
	f := newFixture(t)

	f.set(t, mine)

	assert.Equal(t, []string{"gateway.example.com"}, f.dns.questions())
	deadline, ok := f.dns.lastDeadline()
	require.True(t, ok, "the resolution has a deadline")
	assert.WithinDuration(t, time.Now().Add(credential.ResolveTimeout), deadline, credential.ResolveTimeout)
	assert.False(t, deadline.After(time.Now().Add(credential.ResolveTimeout)))
}

func TestSetResolvesNothingWithoutABaseURL(t *testing.T) {
	f := newFixture(t)

	f.set(t, credential.Credentials{Key: "sk-example"})

	assert.Empty(t, f.dns.questions())
}

func TestSetGivesUpOnAHostThatDoesNotResolveInTime(t *testing.T) {
	f := newFixture(t)
	f.dns.wait = true
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	_, err := f.keeper.Set(ctx, someone, laptop, credential.ClaudeCode, mine)

	require.ErrorIs(t, err, credential.ErrBaseURLUnresolved)
	assert.NotContains(t, err.Error(), "gateway")
}

func TestCheckTellsWhetherTheModelMaySendTheCredentials(t *testing.T) {
	tests := []struct {
		name  string
		addrs []string
		want  error
	}{
		{"a host that resolves to public addresses", []string{"203.0.113.10"}, nil},
		{"a host that resolves to an address of the networks of the server", []string{"203.0.113.10", "10.1.2.3"}, credential.ErrBaseURLRefused},
		{"a host that resolves to the loopback", []string{"::1"}, credential.ErrBaseURLRefused},
		{"a host that resolves to a private IPv4 through NAT64", []string{"64:ff9b::a00:1"}, credential.ErrBaseURLRefused},
		{"a host that resolves to a public IPv4 through NAT64", []string{"64:ff9b::cb00:710a"}, nil},
		{"a host that resolves to the fake IPs of a proxy", []string{"198.18.0.7", "198.19.255.254"}, nil},
		{"a host that resolves to a fake IP through NAT64", []string{"64:ff9b::c612:7"}, credential.ErrBaseURLRefused},
		{"a host that resolves to nothing", nil, credential.ErrBaseURLUnresolved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.set(t, mine)
			f.dns.point("gateway.example.com", tt.addrs...)

			err := f.source.Check(t.Context(), f.kept(t))

			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
			assert.NotContains(t, err.Error(), "gateway")
		})
	}
}

func TestSetTakesANameThatAProxyOfFakeIPsResolvesButNoFakeIPWrittenInTheURL(t *testing.T) {
	f := newFixture(t)
	f.dns.point("gateway.example.com", "198.18.0.7")

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.True(t, changed)
	_, err = f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode,
		credential.Credentials{Key: mine.Key, BaseURL: "https://198.18.0.7"})
	require.ErrorIs(t, err, credential.ErrBaseURLRefused)
}

func TestCheckRefusesABaseURLKeptThatTheServerNoLongerTakes(t *testing.T) {
	f := newFixture(t)
	k := credential.Kept{Credentials: credential.Credentials{Key: "sk-example", BaseURL: "https://127.0.0.1:8443"}}

	require.ErrorIs(t, f.source.Check(t.Context(), k), credential.ErrBaseURLRefused)
	assert.Empty(t, f.dns.questions())
}

func TestCheckTakesTheDefaultOfTheAgentWithoutAsking(t *testing.T) {
	f := newFixture(t)

	require.NoError(t, f.source.Check(t.Context(), credential.Kept{Credentials: credential.Credentials{Key: "sk-example"}}))
	assert.Empty(t, f.dns.questions())
}

func TestSetReplacesCredentialsThatNoLongerOpen(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, os.Remove(f.paths.Key))
	f.reopen(t)

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.NoError(t, err)
	assert.True(t, changed, "credentials sealed under a key of the server lost are given again")
	assert.Equal(t, mine, f.kept(t).Credentials)
}

// reopen opens the keeper and the source again, with a sealer that reads the key of the server
// anew.
func (f *fixture) reopen(t *testing.T) {
	t.Helper()
	s, err := sealed.NewSealer(f.paths)
	require.NoError(t, err)
	f.sealer = s
	f.keeper = credential.NewKeeperAt(f.rows, s, f.releases, f.dns, f.clock.Now)
	f.source = credential.NewSourceAt(f.rows, s, f.dns, f.clock.Now)
}

func TestSetFailsWithTheRowsAndTheKeyOfTheServer(t *testing.T) {
	t.Run("rows that cannot be read", func(t *testing.T) {
		f := newFixture(t)
		f.rows.failWith(errClosed)

		_, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

		require.ErrorIs(t, err, errClosed)
		assert.Contains(t, err.Error(), "read the credentials")
	})
	t.Run("a key of the server open to others", func(t *testing.T) {
		f := newFixture(t)
		f.set(t, mine)
		require.NoError(t, os.Chmod(f.paths.Key, 0o644))
		f.reopen(t)

		_, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, credential.Credentials{Key: "sk-other"})

		require.ErrorIs(t, err, secret.ErrServerKeyExposed)
	})
	t.Run("a key of the server that cannot seal", func(t *testing.T) {
		f := newFixture(t)
		require.NoError(t, os.MkdirAll(filepath.Dir(f.paths.Key), 0o700))
		require.NoError(t, os.WriteFile(f.paths.Key, make([]byte, 32), 0o600))
		require.NoError(t, os.Chmod(f.paths.Key, 0o644))

		_, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

		require.ErrorIs(t, err, secret.ErrServerKeyExposed)
		assert.Contains(t, err.Error(), "seal the credentials")
	})
	t.Run("rows that cannot be written", func(t *testing.T) {
		f := newFixture(t)
		rows := &failingPut{fakeRows: f.rows}
		keeper := credential.NewKeeperAt(rows, f.sealer, f.releases, f.dns, f.clock.Now)

		_, err := keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

		require.ErrorIs(t, err, errClosed)
		assert.Contains(t, err.Error(), "keep the credentials")
		assert.Zero(t, f.releases.count())
	})
}

// failingPut is rows whose writes fail.
type failingPut struct {
	*fakeRows
}

func (*failingPut) Put(context.Context, int64, credential.Row) error {
	return errClosed
}

func TestRemoveForgetsTheCredentialsAndRunsTheWorkTheyHeld(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)

	removed, err := f.keeper.Remove(t.Context(), someone, credential.ClaudeCode)

	require.NoError(t, err)
	assert.True(t, removed)
	_, found, err := f.source.For(t.Context(), someone, credential.ClaudeCode)
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, 2, f.releases.count())
	again, err := f.keeper.Remove(t.Context(), someone, credential.ClaudeCode)
	require.NoError(t, err)
	assert.False(t, again)
	assert.Equal(t, 2, f.releases.count(), "nothing removed releases nothing")
}

func TestRemoveRefusesAnAgentTheServerTakesNoneOf(t *testing.T) {
	_, err := newFixture(t).keeper.Remove(t.Context(), 3, "codex")

	require.ErrorIs(t, err, credential.ErrUnknownAgent)
}

func TestRemoveFailsWithTheRows(t *testing.T) {
	f := newFixture(t)
	f.rows.failWith(errClosed)

	_, err := f.keeper.Remove(t.Context(), someone, credential.ClaudeCode)

	require.ErrorIs(t, err, errClosed)
	assert.Contains(t, err.Error(), "forget the credentials")
}

func TestListTellsWhereTheCredentialsOfThePersonStand(t *testing.T) {
	f := newFixture(t)

	statuses, err := f.keeper.List(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, []credential.Status{{Agent: credential.ClaudeCode}}, statuses, "the server's own")

	f.set(t, mine)
	setAt := f.clock.Now()
	statuses, err = f.keeper.List(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, []credential.Status{{Agent: credential.ClaudeCode, Own: true, SetAt: setAt, Host: "gateway.example.com"}}, statuses)
	f.clock.advance(time.Minute)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), credential.FailureModelNotFound))
	statuses, err = f.keeper.List(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, []credential.Status{{
		Agent: credential.ClaudeCode, Own: true, SetAt: setAt, Host: "gateway.example.com",
		FailedAt: f.clock.Now(), Failure: credential.FailureModelNotFound,
	}}, statuses)

	others, err := f.keeper.List(t.Context(), 4)
	require.NoError(t, err)
	assert.Equal(t, []credential.Status{{Agent: credential.ClaudeCode}}, others, "the credentials of another person")
}

func TestListGivesNoHostForTheDefaultOfTheAgent(t *testing.T) {
	f := newFixture(t)
	f.set(t, credential.Credentials{Key: "sk-example"})

	statuses, err := f.keeper.List(t.Context(), someone)

	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.True(t, statuses[0].Own)
	assert.Empty(t, statuses[0].Host)
}

func TestListTellsThatCredentialsNoLongerOpenBeforeACallMeetsThem(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, os.Remove(f.paths.Key))
	f.reopen(t)

	statuses, err := f.keeper.List(t.Context(), someone)

	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.True(t, statuses[0].Own)
	assert.Equal(t, credential.FailureUnsealable, statuses[0].Failure)
	assert.Zero(t, statuses[0].FailedAt, "no call met them yet")
	assert.Empty(t, statuses[0].Host)
}

func TestListFailsWithTheKeyOfTheServer(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, os.Chmod(f.paths.Key, 0o644))
	f.reopen(t)

	_, err := f.keeper.List(t.Context(), someone)

	require.ErrorIs(t, err, secret.ErrServerKeyExposed)
}

func TestListLeavesOutTheAgentsTheServerTakesNoneOf(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.rows.Put(t.Context(), 3, credential.Row{Agent: "codex", Sealed: []byte("sealed"), SetAt: f.clock.Now()}))

	statuses, err := f.keeper.List(t.Context(), 3)

	require.NoError(t, err)
	assert.Equal(t, []credential.Status{{Agent: credential.ClaudeCode}}, statuses)
}

func TestListFailsWithTheRows(t *testing.T) {
	f := newFixture(t)
	f.rows.failWith(errClosed)

	_, err := f.keeper.List(t.Context(), 3)

	require.ErrorIs(t, err, errClosed)
}

func TestForHasNoCredentialsForTheWorkOfNoPersonNorAPersonWithoutAny(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)

	for _, person := range []int64{0, 4} {
		k, found, err := f.source.For(t.Context(), person, credential.ClaudeCode)

		require.NoError(t, err)
		assert.False(t, found, "person %d", person)
		assert.Zero(t, k)
	}
}

func TestCredentialsMovedToAnotherPersonOrAgentDoNotOpen(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	r := f.rows.row()
	require.NoError(t, f.rows.Put(t.Context(), 4, r))
	moved := r
	moved.Agent = "codex"
	require.NoError(t, f.rows.Put(t.Context(), 3, moved))

	_, _, toPerson := f.source.For(t.Context(), 4, credential.ClaudeCode)
	_, _, toAgent := f.source.For(t.Context(), 3, "codex")

	require.ErrorIs(t, toPerson, secret.ErrUnsealable)
	require.ErrorIs(t, toAgent, secret.ErrUnsealable)
}

func TestCredentialsThatNoLongerOpenAreGivenToRecordTheirFailure(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, os.Remove(f.paths.Key))
	f.reopen(t)

	k, found, err := f.source.For(t.Context(), someone, credential.ClaudeCode)
	require.ErrorIs(t, err, secret.ErrUnsealable)
	require.True(t, found)
	assert.Empty(t, k.Credentials)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, k, credential.FailureUnsealable))

	held, found, err := f.source.For(t.Context(), someone, credential.ClaudeCode)
	require.NoError(t, err, "held credentials are not opened")
	require.True(t, found)
	assert.True(t, held.Held)
	assert.Equal(t, credential.FailureUnsealable, held.Failure)
	assert.Equal(t, f.clock.Now(), held.FailedAt)
}

func TestCredentialsThatDoNotReadDoNotOpen(t *testing.T) {
	f := newFixture(t)
	notJSON, err := f.sealer.Seal(t.Context(), []byte("not json"), []byte("person-credentials-v1:3/claude-code"))
	require.NoError(t, err)
	require.NoError(t, f.rows.Put(t.Context(), 3, credential.Row{Agent: credential.ClaudeCode, Sealed: notJSON, SetAt: f.clock.Now()}))

	_, _, err = f.source.For(t.Context(), someone, credential.ClaudeCode)

	require.ErrorIs(t, err, secret.ErrUnsealable)
	assert.Contains(t, err.Error(), "they do not read")
}

func TestForFailsWithTheRows(t *testing.T) {
	f := newFixture(t)
	f.rows.failWith(errClosed)

	_, _, err := f.source.For(t.Context(), someone, credential.ClaudeCode)

	require.ErrorIs(t, err, errClosed)
}

func TestAFailureHoldsTheCredentialsLongerAtEachFailureInARow(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	failures := []credential.Failure{
		credential.FailureRefused, credential.FailureUnreachable, credential.FailureModelNotFound, credential.FailureUnsealable,
		credential.FailureUnresolved, credential.FailureBaseURLRefused, credential.FailureRefused, credential.FailureRefused,
	}

	for i, why := range failures {
		n := i + 1
		require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), why))
		failedAt := f.clock.Now()

		k := f.kept(t)
		assert.Equal(t, failedAt, k.FailedAt)
		assert.Equal(t, why, k.Failure)
		assert.True(t, k.Held, "failure %d", n)
		assert.Empty(t, k.Credentials, "credentials held are not opened")
		f.clock.advance(credential.HoldFor(n) - time.Nanosecond)
		assert.True(t, f.kept(t).Held, "failure %d", n)
		f.clock.advance(time.Nanosecond)
		k = f.kept(t)
		assert.False(t, k.Held, "failure %d: tried again", n)
		assert.Equal(t, mine, k.Credentials)
	}
}

func TestTheFailureOfACallThatBeganBeforeTheLastFailureIsNotCounted(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	first, second := f.kept(t), f.kept(t)
	f.clock.advance(time.Second)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, first, credential.FailureTimeout))
	failedAt := f.clock.Now()
	f.clock.advance(time.Second)

	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, second, credential.FailureUnreachable))

	r := f.rows.row()
	assert.Equal(t, 1, r.Failures, "the hold of the first failure covers the call that ran with it")
	assert.Equal(t, credential.FailureTimeout, r.Failure)
	assert.Equal(t, failedAt, r.FailedAt)
	f.clock.advance(credential.HoldFor(1))
	third := f.kept(t)
	require.False(t, third.Held)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, third, credential.FailureUnreachable))
	assert.Equal(t, 2, f.rows.row().Failures, "a call that began once the hold was over")
}

func TestSetRefusesCredentialsWhoseMachineWasRemovedMeanwhile(t *testing.T) {
	f := newFixture(t)
	f.rows.removeMachine(laptop)

	changed, err := f.keeper.Set(t.Context(), someone, laptop, credential.ClaudeCode, mine)

	require.ErrorIs(t, err, credential.ErrMachineRemoved)
	assert.False(t, changed)
	assert.NotContains(t, err.Error(), mine.Key)
	assert.Zero(t, f.rows.row())
	assert.Zero(t, f.releases.count(), "nothing given, nothing released")
}

func TestHoldForDoublesFromAMinuteToAnHour(t *testing.T) {
	for n, want := range map[int]time.Duration{
		1: time.Minute, 2: 2 * time.Minute, 3: 4 * time.Minute, 6: 32 * time.Minute, 7: time.Hour, 50: time.Hour,
	} {
		assert.Equal(t, want, credential.HoldFor(n), "failure %d", n)
	}
}

func TestAWorkingCallForgetsTheFailures(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, f.kept(t), credential.FailureRefused))
	f.clock.advance(time.Minute)

	require.NoError(t, f.source.Worked(t.Context(), someone, credential.ClaudeCode, f.kept(t)))

	k := f.kept(t)
	assert.Zero(t, k.FailedAt)
	assert.Empty(t, k.Failure)
	assert.False(t, k.Held)
	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, k, credential.FailureRefused))
	assert.Equal(t, 1, f.rows.row().Failures, "the failures in a row start over")
}

func TestTheFailureOfCredentialsReplacedSinceMarksNothing(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	old := f.kept(t)
	f.set(t, credential.Credentials{Key: "sk-other"})

	require.NoError(t, f.source.Failed(t.Context(), someone, credential.ClaudeCode, old, credential.FailureRefused))
	require.NoError(t, f.source.Worked(t.Context(), someone, credential.ClaudeCode, old))

	k := f.kept(t)
	assert.Zero(t, k.FailedAt)
	assert.False(t, k.Held)
	assert.NotEqual(t, old.Seal(), k.Seal())
}

func TestFailedAndWorkedFailWithTheRows(t *testing.T) {
	f := newFixture(t)
	f.set(t, mine)
	k := f.kept(t)
	f.rows.failWith(errClosed)

	failed := f.source.Failed(t.Context(), someone, credential.ClaudeCode, k, credential.FailureRefused)
	worked := f.source.Worked(t.Context(), someone, credential.ClaudeCode, k)

	require.ErrorIs(t, failed, errClosed)
	require.ErrorIs(t, worked, errClosed)
}
