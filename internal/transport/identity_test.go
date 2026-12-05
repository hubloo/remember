package transport_test

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/transport"
)

var (
	ownMachine = transport.Machine{ID: 1, PersonID: 1}
	laptop     = transport.Machine{ID: 2, PersonID: 1}
)

func TestIdentityFromGivesTheIdentityOfTheRequest(t *testing.T) {
	for name, id := range map[string]transport.Identity{
		"local":   {Kind: transport.KindLocal, Machine: ownMachine},
		"machine": {Kind: transport.KindMachine, Machine: laptop, Key: []byte{1}},
	} {
		got, err := transport.IdentityFrom(transport.WithIdentity(t.Context(), id))

		require.NoError(t, err, name)
		assert.Equal(t, id, got, name)
	}
}

func TestIdentityFromKeepsTheKeyFromTheCaller(t *testing.T) {
	key := []byte{1, 2, 3}
	ctx := transport.WithIdentity(t.Context(), transport.Identity{Kind: transport.KindMachine, Machine: laptop, Key: key})
	got, err := transport.IdentityFrom(ctx)
	require.NoError(t, err)

	got.Key[0] = 9

	again, err := transport.IdentityFrom(ctx)
	require.NoError(t, err)
	assert.Equal(t, []byte{1, 2, 3}, again.Key, "a route that changes the key changes it for itself alone")
}

// incomplete are identities that do not say all their kind needs, or say what another kind would.
var incomplete = map[string]transport.Identity{
	"none":                         {},
	"a kind no one knows":          {Kind: transport.Kind(42), Machine: laptop, Key: []byte{1}},
	"local without machine":        {Kind: transport.KindLocal},
	"local without owner":          {Kind: transport.KindLocal, Machine: transport.Machine{ID: 1}},
	"local with a key":             {Kind: transport.KindLocal, Machine: ownMachine, Key: []byte{1}},
	"a machine without id":         {Kind: transport.KindMachine, Machine: transport.Machine{PersonID: 1}, Key: []byte{1}},
	"a machine without owner":      {Kind: transport.KindMachine, Machine: transport.Machine{ID: 2}, Key: []byte{1}},
	"a machine with a negative id": {Kind: transport.KindMachine, Machine: transport.Machine{ID: -2, PersonID: 1}, Key: []byte{1}},
	"a machine without key":        {Kind: transport.KindMachine, Machine: laptop},
	"joining without key":          {Kind: transport.KindJoining},
	"joining as a machine":         {Kind: transport.KindJoining, Machine: laptop, Key: []byte{1}},
}

func TestIdentityFromRefusesARequestWithoutAWholeIdentity(t *testing.T) {
	_, err := transport.IdentityFrom(t.Context())
	require.ErrorIs(t, err, transport.ErrUnauthenticated, "no identity")

	for name, id := range incomplete {
		got, err := transport.IdentityFrom(transport.WithIdentity(t.Context(), id))

		require.ErrorIs(t, err, transport.ErrUnauthenticated, name)
		assert.Equal(t, transport.Identity{}, got, name)
	}
}

func TestIdentityFromRefusesAJoiningMachine(t *testing.T) {
	joining := transport.Identity{Kind: transport.KindJoining, Key: []byte{1}}

	got, err := transport.IdentityFrom(transport.WithIdentity(t.Context(), joining))

	require.ErrorIs(t, err, transport.ErrUnauthenticated, "no route serves a machine that joins")
	assert.Equal(t, transport.Identity{}, got)
}

func TestJoiningKeyFromGivesTheKeyOfAJoiningMachineAlone(t *testing.T) {
	key := []byte{1, 2, 3}
	ctx := transport.WithIdentity(t.Context(), transport.Identity{Kind: transport.KindJoining, Key: key})

	got, err := transport.JoiningKeyFrom(ctx)

	require.NoError(t, err)
	assert.Equal(t, key, got)
	got[0] = 9
	again, err := transport.JoiningKeyFrom(ctx)
	require.NoError(t, err)
	assert.Equal(t, key, again, "the key is kept from the caller")

	_, err = transport.JoiningKeyFrom(t.Context())
	require.ErrorIs(t, err, transport.ErrUnauthenticated, "no identity")
	for name, id := range map[string]transport.Identity{
		"local":   {Kind: transport.KindLocal, Machine: ownMachine},
		"machine": {Kind: transport.KindMachine, Machine: laptop, Key: key},
	} {
		_, err := transport.JoiningKeyFrom(transport.WithIdentity(t.Context(), id))

		require.ErrorIs(t, err, transport.ErrUnauthenticated, name)
	}
	for name, id := range incomplete {
		_, err := transport.JoiningKeyFrom(transport.WithIdentity(t.Context(), id))

		require.ErrorIs(t, err, transport.ErrUnauthenticated, name)
	}
}

func TestAFingerprintIsTheDigestOfTheKey(t *testing.T) {
	key := []byte("the DER of a key")

	f := transport.FingerprintOf(key)

	assert.Equal(t, transport.Fingerprint(sha256.Sum256(key)), f)
	assert.Len(t, f.String(), 43, "base64url without padding")
	assert.NotContains(t, f.String(), "=")
	parsed, err := transport.ParseFingerprint(f.String())
	require.NoError(t, err)
	assert.Equal(t, f, parsed)
}

func TestParseFingerprintRefusesAnythingElse(t *testing.T) {
	text := transport.FingerprintOf([]byte("key")).String()

	for name, bad := range map[string]string{
		"empty":       "",
		"short":       text[:40],
		"padded":      text + "=",
		"not base64":  strings.Repeat("!", 43),
		"std base64":  strings.ReplaceAll(strings.ReplaceAll(text, "-", "+"), "_", "/") + "+",
		"one byte on": text + "AA",
	} {
		_, err := transport.ParseFingerprint(bad)

		require.ErrorIs(t, err, transport.ErrInvalidFingerprint, name)
		assert.EqualError(t, err, transport.ErrInvalidFingerprint.Error(), "%s: the text is never quoted", name)
	}
}
