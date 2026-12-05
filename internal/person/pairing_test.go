package person_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// decode returns the PairingCode the text of a code carries.
func decode(t *testing.T, text string) *rememberv1.PairingCode {
	t.Helper()
	code, err := person.DecodeCode(text)
	require.NoError(t, err)
	return code
}

// counted returns the n bytes a fresh counter gives after skip.
func counted(skip, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(skip + i)
	}
	return b
}

func TestACodeForTheOwnerCarriesWhatAMachineNeedsToJoin(t *testing.T) {
	f := withOwner(t, newFixture(t))
	local, err := f.people.Local(t.Context())
	require.NoError(t, err)

	issued, err := f.people.CreateCode(t.Context(), "")

	require.NoError(t, err)
	assert.Equal(t, local.PersonID, issued.Person.ID)
	assert.Equal(t, "ada", issued.Person.Name)
	assert.Equal(t, start.Add(10*time.Minute), issued.ExpiresAt)
	code := decode(t, issued.Text)
	assert.Equal(t, publicURL, code.GetAddress())
	assert.Equal(t, rememberv1.NetworkMode_NETWORK_MODE_MTLS, code.GetMode())
	assert.Equal(t, transport.FingerprintOf(f.server).String(), code.GetServerKeyId())
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(counted(0, 16)), code.GetCodeId())
	assert.Equal(t, counted(16, person.SecretSize), code.GetSecret())
	pending, err := f.people.PairingPending(t.Context())
	require.NoError(t, err)
	assert.True(t, pending)
}

func TestACodeIsNeverLogged(t *testing.T) {
	f := withOwner(t, newFixture(t))

	issued, err := f.people.CreateCode(t.Context(), "")

	require.NoError(t, err)
	code := decode(t, issued.Text)
	logs := f.logs.String()
	assert.Contains(t, logs, "made a pairing code")
	for _, secret := range []string{
		issued.Text, code.GetCodeId(), base64.RawURLEncoding.EncodeToString(code.GetSecret()),
		base64.StdEncoding.EncodeToString(code.GetSecret()),
	} {
		assert.NotContains(t, logs, secret)
	}
}

func TestACodeBehindCloudflarePinsNoKey(t *testing.T) {
	f := withOwner(t, newFixture(t, func(o *person.Options) {
		o.Network.Mode = config.NetworkCloudflare
		o.ServerKey = nil
	}))

	issued, err := f.people.CreateCode(t.Context(), "")

	require.NoError(t, err)
	code := decode(t, issued.Text)
	assert.Equal(t, rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE, code.GetMode())
	assert.Empty(t, code.GetServerKeyId())
}

func TestACodeForANewNameMakesThePerson(t *testing.T) {
	f := withOwner(t, newFixture(t))

	issued, err := f.people.CreateCode(t.Context(), "grace")

	require.NoError(t, err)
	assert.Equal(t, "grace", issued.Person.Name)
	assert.Equal(t, start, issued.Person.CreatedAt)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM people WHERE id = ? AND name = 'grace' AND created_at = ?",
		issued.Person.ID, start.UnixNano()))
	assert.Contains(t, f.logs.String(), "made a person")
}

func TestACodeForANameTakenPairsThePersonWhoGoesByIt(t *testing.T) {
	f := withOwner(t, newFixture(t))
	first, err := f.people.CreateCode(t.Context(), "grace")
	require.NoError(t, err)
	f.clock.Advance(time.Minute)

	second, err := f.people.CreateCode(t.Context(), "grace")

	require.NoError(t, err)
	assert.Equal(t, first.Person, second.Person)
	assert.NotEqual(t, first.Text, second.Text)
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM people"))
	named, err := f.people.CreateCode(t.Context(), "ada")
	require.NoError(t, err)
	local, err := f.people.Local(t.Context())
	require.NoError(t, err)
	assert.Equal(t, local.PersonID, named.Person.ID, "the owner by name")
}

func TestACodeIsMadeForANameAPersonMayHave(t *testing.T) {
	f := withOwner(t, newFixture(t))

	_, err := f.people.CreateCode(t.Context(), "-grace")

	require.ErrorIs(t, err, person.ErrInvalidArgument)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM people"), "nobody made")
}

func TestACodeIsMadeOnlyWhereAMachineCanJoin(t *testing.T) {
	for _, c := range []struct {
		network config.Network
		want    error
	}{
		{config.Network{Mode: config.NetworkOff, Address: ":7444"}, person.ErrNetworkOff},
		{config.Network{Mode: config.NetworkOff, Address: ":7444", PublicURL: publicURL}, person.ErrNetworkOff},
		{config.Network{Mode: "", Address: ":7444", PublicURL: publicURL}, person.ErrNetworkOff},
		{config.Network{Mode: config.NetworkMTLS, Address: ":7444"}, person.ErrPublicURLMissing},
		{config.Network{Mode: config.NetworkCloudflare, Address: ":7444"}, person.ErrPublicURLMissing},
	} {
		f := withOwner(t, newFixture(t, func(o *person.Options) { o.Network = c.network }))

		_, err := f.people.CreateCode(t.Context(), "grace")

		require.ErrorIs(t, err, c.want, c.network)
		pending, err := f.people.PairingPending(t.Context())
		require.NoError(t, err)
		assert.False(t, pending)
		assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM people"), "nobody made")
	}
}

func TestACodeForTheOwnerWaitsForTheOwner(t *testing.T) {
	f := newFixture(t)

	_, err := f.people.CreateCode(t.Context(), "")

	require.ErrorIs(t, err, person.ErrNoOwner)
}

func TestACodeInMTLSNeedsTheKeyOfTheServer(t *testing.T) {
	for name, key := range map[string]person.ServerKey{
		"none":       nil,
		"unreadable": serverKey{err: errFailure},
	} {
		t.Run(name, func(t *testing.T) {
			f := withOwner(t, newFixture(t, func(o *person.Options) { o.ServerKey = key }))

			_, err := f.people.CreateCode(t.Context(), "")

			require.ErrorContains(t, err, "read the key of the server")
		})
	}
}

func TestACodeNeedsRandomness(t *testing.T) {
	f := withOwner(t, newFixture(t, func(o *person.Options) { o.Random = failingReader{} }))

	_, err := f.people.CreateCode(t.Context(), "")

	require.ErrorIs(t, err, errFailure)
	require.ErrorContains(t, err, "make the identifier of a pairing code")
}

func TestACodeNeedsRandomnessForItsSecret(t *testing.T) {
	f := withOwner(t, newFixture(t, func(o *person.Options) { o.Random = &limitedReader{n: 16} }))

	_, err := f.people.CreateCode(t.Context(), "")

	require.ErrorContains(t, err, "make the secret of a pairing code")
}

func TestACodeThatCannotBeWrittenIsNotKept(t *testing.T) {
	f := withOwner(t, newFixture(t, func(o *person.Options) { o.Network.PublicURL = "https://\xff" }))

	_, err := f.people.CreateCode(t.Context(), "")

	require.ErrorContains(t, err, "encode a pairing code")
	pending, err := f.people.PairingPending(t.Context())
	require.NoError(t, err)
	assert.False(t, pending)
}

func TestANewCodeSweepsTheCodesNoLongerPending(t *testing.T) {
	f := withOwner(t, newFixture(t))
	old, err := f.people.CreateCode(t.Context(), "")
	require.NoError(t, err)
	f.clock.Advance(person.CodeLifetime)

	_, err = f.people.CreateCode(t.Context(), "")

	require.NoError(t, err)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM pairing_codes WHERE id = ?", decode(t, old.Text).GetCodeId()))
}

func TestTheServerKeepsTheHashOfTheSecretAlone(t *testing.T) {
	f := withOwner(t, newFixture(t))

	issued, err := f.people.CreateCode(t.Context(), "")

	require.NoError(t, err)
	secret := decode(t, issued.Text).GetSecret()
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM pairing_codes"))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM pairing_codes WHERE instr(secret_sha256, ?) > 0", secret))
}

func TestACodeIsPendingUntilItExpires(t *testing.T) {
	f := withOwner(t, newFixture(t))
	pending := func() bool {
		t.Helper()
		pending, err := f.people.PairingPending(t.Context())
		require.NoError(t, err)
		return pending
	}
	assert.False(t, pending())
	_, err := f.people.CreateCode(t.Context(), "")
	require.NoError(t, err)

	f.clock.Advance(person.CodeLifetime - 1)
	assert.True(t, pending())
	f.clock.Advance(1)
	assert.False(t, pending())
}

func TestWhetherACodeIsPendingSaysWhatFailed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	require.NoError(t, f.db.Close())

	_, err := f.people.PairingPending(t.Context())

	require.ErrorContains(t, err, "tell whether a pairing code is pending")
}

func TestACodeIsNotMadeWhenTheRepositoriesFail(t *testing.T) {
	for name, fail := range map[string]func(m *mocked){
		"the pruning": func(m *mocked) {
			m.codes.EXPECT().Prune(mock.Anything, start).Return(errFailure)
		},
		"the machine of the server": func(m *mocked) {
			m.codes.EXPECT().Prune(mock.Anything, start).Return(nil)
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{}, errFailure)
		},
		"the owner": func(m *mocked) {
			m.codes.EXPECT().Prune(mock.Anything, start).Return(nil)
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{ID: 1, PersonID: 1}, nil)
			m.persons.EXPECT().Get(mock.Anything, int64(1)).Return(person.Person{}, errFailure)
		},
		"the code": func(m *mocked) {
			m.codes.EXPECT().Prune(mock.Anything, start).Return(nil)
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{ID: 1, PersonID: 1}, nil)
			m.persons.EXPECT().Get(mock.Anything, int64(1)).Return(person.Person{ID: 1, Name: "ada"}, nil)
			m.codes.EXPECT().Add(mock.Anything, mock.Anything).Return(errFailure)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMocked(t)
			fail(m)

			_, err := m.people.CreateCode(t.Context(), "")

			require.ErrorIs(t, err, errFailure)
			require.ErrorContains(t, err, "make a pairing code")
		})
	}
}

func TestACodeTakesTheClockAndTheRandomnessOfTheSystemByDefault(t *testing.T) {
	f := newFixture(t)
	p := person.New(f.repositories(), person.Options{
		Owner:     person.Owner{Name: "ada", Machine: "server"},
		Network:   config.Network{Mode: config.NetworkCloudflare, Address: "127.0.0.1:7444", PublicURL: publicURL},
		ServerKey: nil,
	}, zerolog.Nop())
	require.NoError(t, p.EnsureOwner(t.Context()))
	before := time.Now()

	first, err := p.CreateCode(t.Context(), "")
	require.NoError(t, err)
	second, err := p.CreateCode(t.Context(), "")
	require.NoError(t, err)

	assert.WithinDuration(t, before.Add(person.CodeLifetime), first.ExpiresAt, time.Minute)
	assert.NotEqual(t, decode(t, first.Text).GetSecret(), decode(t, second.Text).GetSecret())
	assert.NotEqual(t, decode(t, first.Text).GetCodeId(), decode(t, second.Text).GetCodeId())
}
