package person_test

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/transport"
)

// newJoining returns the request of a machine named laptop joining with the code issued, its key
// proved by its transport.
func newJoining(t *testing.T, issued person.Issued) person.JoinRequest {
	t.Helper()
	code := decode(t, issued.Text)
	key := newKey(t)
	return person.JoinRequest{
		CodeID:      code.GetCodeId(),
		Secret:      code.GetSecret(),
		MachineName: "laptop",
		PublicKey:   key,
		ProvedKey:   key,
	}
}

// joined returns a machine named name of the fixture, joined for the person named personName: the
// owner when empty.
func joined(t *testing.T, f *fixture, personName, name string) person.Joined {
	t.Helper()
	issued, err := f.people.CreateCode(t.Context(), personName)
	require.NoError(t, err)
	req := newJoining(t, issued)
	req.MachineName = name
	j, err := f.people.Join(t.Context(), req)
	require.NoError(t, err)
	return j
}

// pendingCode returns a code of the fixture for grace, pending.
func pendingCode(t *testing.T, f *fixture) person.Issued {
	t.Helper()
	issued, err := f.people.CreateCode(t.Context(), "grace")
	require.NoError(t, err)
	return issued
}

// failedAttempts returns how many wrong secrets the code of issued met.
func failedAttempts(t *testing.T, f *fixture, issued person.Issued) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.QueryRowContext(t.Context(), "SELECT failed_attempts FROM pairing_codes WHERE id = ?",
		decode(t, issued.Text).GetCodeId()).Scan(&n))
	return n
}

func TestAMachineJoinsWithACodeForItsPerson(t *testing.T) {
	f := withOwner(t, newFixture(t))
	issued := pendingCode(t, f)
	req := newJoining(t, issued)
	f.clock.Advance(time.Minute)

	joined, err := f.people.Join(t.Context(), req)

	require.NoError(t, err)
	assert.Equal(t, issued.Person, joined.Person)
	assert.Equal(t, person.Machine{
		ID: joined.Machine.ID, PersonID: issued.Person.ID, Name: "laptop", PublicKey: req.PublicKey,
		JoinedAt: start.Add(time.Minute),
	}, joined.Machine)
	hash := sha256.Sum256(req.PublicKey)
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(hash[:]), joined.Machine.KeyID())
	machine, err := f.people.ByKey(t.Context(), req.PublicKey)
	require.NoError(t, err)
	assert.Equal(t, transport.Machine{ID: joined.Machine.ID, PersonID: issued.Person.ID}, machine)
	pending, err := f.people.PairingPending(t.Context())
	require.NoError(t, err)
	assert.False(t, pending, "the code is used")
	assert.Contains(t, f.logs.String(), "paired a machine")
}

func TestAJoinWhoseTransportProvedNoKeyIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		mode  config.NetworkMode
		proof []byte
	}{
		"mtls without a key":         {config.NetworkMTLS, nil},
		"mtls with an empty key":     {config.NetworkMTLS, []byte{}},
		"cloudflare without a proof": {config.NetworkCloudflare, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := withOwner(t, newFixture(t, func(o *person.Options) { o.Network.Mode = c.mode }))
			issued := pendingCode(t, f)
			req := newJoining(t, issued)
			req.ProvedKey = c.proof
			f.logs.Reset()

			_, err := f.people.Join(t.Context(), req)

			require.Equal(t, person.ErrPairingRefused, err)
			assert.Contains(t, f.logs.String(), "key not proved by the transport")
			_, err = f.people.ByKey(t.Context(), req.PublicKey)
			require.ErrorIs(t, err, transport.ErrUnknownMachine, "nothing registered")
			assert.Zero(t, failedAttempts(t, f, issued))
			pending, err := f.people.PairingPending(t.Context())
			require.NoError(t, err)
			assert.True(t, pending)
		})
	}
}

func TestACodeServesOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	issued := pendingCode(t, f)
	_, err := f.people.Join(t.Context(), newJoining(t, issued))
	require.NoError(t, err)

	_, err = f.people.Join(t.Context(), newJoining(t, issued))

	require.ErrorIs(t, err, person.ErrPairingRefused)
	assert.Contains(t, f.logs.String(), "code used")
}

func TestAJoinIsRefusedAlikeWhateverTheCause(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, f *fixture, req *person.JoinRequest)
		reason string
	}{
		"an unknown code": {func(_ *testing.T, _ *fixture, req *person.JoinRequest) { req.CodeID = "a-code-nobody-made" }, "unknown code"},
		"no code":         {func(_ *testing.T, _ *fixture, req *person.JoinRequest) { req.CodeID = "" }, "unknown code"},
		"a wrong secret": {func(_ *testing.T, _ *fixture, req *person.JoinRequest) {
			req.Secret = bytes.Repeat([]byte{1}, person.SecretSize)
		}, "wrong secret"},
		"a secret cut short": {func(_ *testing.T, _ *fixture, req *person.JoinRequest) {
			req.Secret = req.Secret[:person.SecretSize-1]
		}, "wrong secret"},
		"no secret": {func(_ *testing.T, _ *fixture, req *person.JoinRequest) { req.Secret = nil }, "wrong secret"},
		"an expired code": {func(_ *testing.T, f *fixture, _ *person.JoinRequest) {
			f.clock.Advance(person.CodeLifetime)
		}, "code expired"},
		"a key not the one the transport proved": {func(t *testing.T, _ *fixture, req *person.JoinRequest) {
			req.ProvedKey = newKey(t)
		}, "key not proved by the transport"},
	} {
		t.Run(name, func(t *testing.T) {
			f := withOwner(t, newFixture(t))
			issued := pendingCode(t, f)
			req := newJoining(t, issued)
			c.change(t, f, &req)
			f.logs.Reset()

			joined, err := f.people.Join(t.Context(), req)

			require.Equal(t, person.ErrPairingRefused, err, "the same error, wrapping nothing")
			assert.Equal(t, person.Joined{}, joined)
			assert.Contains(t, f.logs.String(), c.reason)
			for _, secret := range []string{issued.Text, req.CodeID, base64.RawURLEncoding.EncodeToString(req.Secret)} {
				if secret != "" {
					assert.NotContains(t, f.logs.String(), secret)
				}
			}
			_, err = f.people.ByKey(t.Context(), req.PublicKey)
			require.ErrorIs(t, err, transport.ErrUnknownMachine, "nothing registered")
		})
	}
}

func TestACodeRefusedForAnotherReasonThanItsSecretStaysAsItWas(t *testing.T) {
	f := withOwner(t, newFixture(t))
	issued := pendingCode(t, f)
	req := newJoining(t, issued)
	unproved := req
	unproved.ProvedKey = newKey(t)
	_, err := f.people.Join(t.Context(), unproved)
	require.ErrorIs(t, err, person.ErrPairingRefused)

	_, err = f.people.Join(t.Context(), req)

	require.NoError(t, err)
	assert.Zero(t, failedAttempts(t, f, issued))
}

func TestWrongSecretsBurnACode(t *testing.T) {
	f := withOwner(t, newFixture(t))
	issued := pendingCode(t, f)
	req := newJoining(t, issued)
	wrong := req
	wrong.Secret = bytes.Repeat([]byte{1}, person.SecretSize)
	for range person.MaxFailedAttempts - 1 {
		_, err := f.people.Join(t.Context(), wrong)
		require.ErrorIs(t, err, person.ErrPairingRefused)
	}
	pending, err := f.people.PairingPending(t.Context())
	require.NoError(t, err)
	require.True(t, pending, "not burnt yet")
	_, err = f.people.Join(t.Context(), wrong)
	require.ErrorIs(t, err, person.ErrPairingRefused)
	f.logs.Reset()

	_, err = f.people.Join(t.Context(), req)

	require.Equal(t, person.ErrPairingRefused, err)
	assert.Contains(t, f.logs.String(), "code burnt")
	assert.Equal(t, person.MaxFailedAttempts, failedAttempts(t, f, issued))
	pending, err = f.people.PairingPending(t.Context())
	require.NoError(t, err)
	assert.False(t, pending)
}

func TestAKeyRegisteredIsRefusedAndTheCodeStaysPending(t *testing.T) {
	f := withOwner(t, newFixture(t))
	first := joined(t, f, "", "laptop")
	issued := pendingCode(t, f)
	again := newJoining(t, issued)
	again.PublicKey, again.ProvedKey = first.Machine.PublicKey, first.Machine.PublicKey

	_, err := f.people.Join(t.Context(), again)

	require.ErrorIs(t, err, person.ErrPairingRefused)
	require.ErrorIs(t, err, person.ErrKeyRegistered, "the holder of the code learns why")
	assert.Contains(t, f.logs.String(), "key registered")
	pending, err := f.people.PairingPending(t.Context())
	require.NoError(t, err)
	assert.True(t, pending, "a code is used only by a join that succeeds")
	_, err = f.people.Join(t.Context(), newJoining(t, issued))
	require.NoError(t, err, "with a new key")
}

func TestACodePairsOneMachineWhateverTheJoinsAtOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	issued := pendingCode(t, f)
	const joins = 8
	reqs := make([]person.JoinRequest, joins)
	for i := range reqs {
		reqs[i] = newJoining(t, issued)
	}
	errs := make([]error, joins)
	var wg sync.WaitGroup
	for i := range reqs {
		wg.Go(func() { _, errs[i] = f.people.Join(t.Context(), reqs[i]) })
	}
	wg.Wait()

	paired := 0
	for _, err := range errs {
		if err == nil {
			paired++
			continue
		}
		require.Equal(t, person.ErrPairingRefused, err)
	}
	assert.Equal(t, 1, paired)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM machines WHERE public_key IS NOT NULL"))
}

func TestAJoinThatIsNotValidAsItIsLeavesTheCodeAlone(t *testing.T) {
	x25519Key := func(t *testing.T) []byte {
		t.Helper()
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		require.NoError(t, err)
		der, err := x509.MarshalPKIXPublicKey(key.PublicKey())
		require.NoError(t, err)
		return der
	}
	for name, change := range map[string]func(t *testing.T, req *person.JoinRequest){
		"no key":           func(_ *testing.T, req *person.JoinRequest) { req.PublicKey = nil },
		"no key at all":    func(_ *testing.T, req *person.JoinRequest) { req.PublicKey = []byte("key") },
		"another curve":    func(t *testing.T, req *person.JoinRequest) { req.PublicKey = x25519Key(t) },
		"no machine name":  func(_ *testing.T, req *person.JoinRequest) { req.MachineName = "" },
		"a name reversing": func(_ *testing.T, req *person.JoinRequest) { req.MachineName = "laptop\u202e" },
	} {
		t.Run(name, func(t *testing.T) {
			f := withOwner(t, newFixture(t))
			issued := pendingCode(t, f)
			req := newJoining(t, issued)
			req.Secret = bytes.Repeat([]byte{1}, person.SecretSize)
			change(t, &req)

			_, err := f.people.Join(t.Context(), req)

			require.ErrorIs(t, err, person.ErrInvalidArgument)
			assert.Zero(t, failedAttempts(t, f, issued), "refused before the code is looked at")
		})
	}
}

func TestAJoinSaysWhatFailed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	req := newJoining(t, pendingCode(t, f))
	require.NoError(t, f.db.Close())

	_, err := f.people.Join(t.Context(), req)

	require.ErrorContains(t, err, "pair a machine")
	require.NotErrorIs(t, err, person.ErrPairingRefused)
}

func TestACodeFoundUsedAsItIsUsedRefusesTheJoin(t *testing.T) {
	secret := counted(16, person.SecretSize)
	m := newMocked(t)
	m.codes.EXPECT().Get(mock.Anything, "code").Return(person.Code{
		ID: "code", PersonID: 2, SecretHash: sha256.Sum256(secret), CreatedAt: start,
		ExpiresAt: start.Add(person.CodeLifetime),
	}, nil)
	m.persons.EXPECT().Get(mock.Anything, int64(2)).Return(person.Person{ID: 2, Name: "grace"}, nil)
	m.machines.EXPECT().Add(mock.Anything, int64(2), "laptop", mock.Anything, start).
		Return(person.Machine{ID: 3, PersonID: 2}, nil)
	m.codes.EXPECT().Use(mock.Anything, "code", start).Return(person.ErrCodeNotFound)
	key := newKey(t)

	_, err := m.people.Join(t.Context(), person.JoinRequest{
		CodeID: "code", Secret: secret, MachineName: "laptop", PublicKey: key, ProvedKey: key,
	})

	require.Equal(t, person.ErrPairingRefused, err)
}

func TestAJoinIsNotMadeWhenTheRepositoriesFail(t *testing.T) {
	secret := counted(16, person.SecretSize)
	code := person.Code{
		ID: "code", PersonID: 2, SecretHash: sha256.Sum256(secret), CreatedAt: start,
		ExpiresAt: start.Add(person.CodeLifetime),
	}
	for name, fail := range map[string]func(m *mocked){
		"the code": func(m *mocked) {
			m.codes.EXPECT().Get(mock.Anything, "code").Return(person.Code{}, errFailure)
		},
		"the count of a wrong secret": func(m *mocked) {
			wrong := code
			wrong.SecretHash = sha256.Sum256([]byte("another"))
			m.codes.EXPECT().Get(mock.Anything, "code").Return(wrong, nil)
			m.codes.EXPECT().Fail(mock.Anything, "code").Return(errFailure)
		},
		"the person": func(m *mocked) {
			m.codes.EXPECT().Get(mock.Anything, "code").Return(code, nil)
			m.persons.EXPECT().Get(mock.Anything, int64(2)).Return(person.Person{}, errFailure)
		},
		"the machine": func(m *mocked) {
			m.codes.EXPECT().Get(mock.Anything, "code").Return(code, nil)
			m.persons.EXPECT().Get(mock.Anything, int64(2)).Return(person.Person{ID: 2, Name: "grace"}, nil)
			m.machines.EXPECT().Add(mock.Anything, int64(2), "laptop", mock.Anything, start).
				Return(person.Machine{}, errFailure)
		},
		"the use of the code": func(m *mocked) {
			m.codes.EXPECT().Get(mock.Anything, "code").Return(code, nil)
			m.persons.EXPECT().Get(mock.Anything, int64(2)).Return(person.Person{ID: 2, Name: "grace"}, nil)
			m.machines.EXPECT().Add(mock.Anything, int64(2), "laptop", mock.Anything, start).
				Return(person.Machine{ID: 3, PersonID: 2}, nil)
			m.codes.EXPECT().Use(mock.Anything, "code", start).Return(errFailure)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMocked(t)
			fail(m)
			key := newKey(t)

			_, err := m.people.Join(t.Context(), person.JoinRequest{
				CodeID: "code", Secret: secret, MachineName: "laptop", PublicKey: key, ProvedKey: key,
			})

			require.ErrorIs(t, err, errFailure)
			require.ErrorContains(t, err, "pair a machine")
		})
	}
}

func TestNoKeyNamesAMachineTheServerDoesNotKnow(t *testing.T) {
	f := withOwner(t, newFixture(t))
	joined(t, f, "", "laptop")

	for _, key := range [][]byte{nil, {}, newKey(t)} {
		_, err := f.people.ByKey(t.Context(), key)
		require.ErrorIs(t, err, transport.ErrUnknownMachine)
	}
}

func TestTheMachineOfAKeySaysWhatFailed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	require.NoError(t, f.db.Close())

	_, err := f.people.ByKey(t.Context(), newKey(t))

	require.ErrorContains(t, err, "find the machine of a key")
	require.NotErrorIs(t, err, transport.ErrUnknownMachine)
}
