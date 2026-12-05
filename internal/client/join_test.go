package client_test

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	keystoremocks "github.com/hubloo/remember/internal/keystore/mocks"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// joinedAt is when the machines of the tests join.
var joinedAt = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// joiner is the join of a server of the tests: it takes the code code-1 with the secret of the
// tests from a machine that proves the key it pairs, and answers what answer gives.
type joiner struct {
	asked  atomic.Pointer[rememberv1.JoinRequest]
	answer func(w http.ResponseWriter, r *http.Request)
}

func (j *joiner) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := &rememberv1.JoinRequest{}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/join" || readMessage(r, req) != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "no such route")
		return
	}
	j.asked.Store(req)
	key, err := transport.JoiningKeyFrom(r.Context())
	if err != nil || !bytes.Equal(key, req.GetPublicKey()) || req.GetCodeId() != "code-1" || !bytes.Equal(req.GetSecret(), secret) {
		writeError(w, r, http.StatusUnauthorized, "PAIRING_REFUSED", "the pairing is refused")
		return
	}
	j.answer(w, r)
}

// welcome answers the person and the machine of a join that succeeds.
func welcome(w http.ResponseWriter, r *http.Request) {
	writeMessage(w, r, http.StatusOK, &rememberv1.JoinResponse{
		Person:  &rememberv1.Person{Id: 1, Name: "ada"},
		Machine: &rememberv1.Machine{Id: 2, Name: "laptop", KeyId: "abc", JoinedAt: timestamppb.New(joinedAt)},
	})
}

// newJoining serves the join j, with a pairing code pending, and returns the code of the server.
func newJoining(t *testing.T, j *joiner, routes http.Handler) (*network, string) {
	t.Helper()
	n := listen(t, transport.Listener{Handler: routes, Join: j})
	n.pending.Store(true)
	return n, encodeCode(t, aCode(n.url, n.pin(t)))
}

func TestJoinPairsTheMachineAndKeepsItsPairing(t *testing.T) {
	home := newHome(t)
	j := &joiner{answer: welcome}
	n, code := newJoining(t, j, http.HandlerFunc(version))

	got, err := client.Join(t.Context(), home, machineKeys(home), code, "laptop")

	require.NoError(t, err)
	want := client.Pairing{
		Server: n.url, Mode: config.NetworkMTLS, ServerKey: n.pin(t),
		Machine: client.Machine{ID: 2, Name: "laptop"}, Person: client.Person{ID: 1, Name: "ada"}, JoinedAt: joinedAt,
	}
	assert.Equal(t, want, got)
	kept, err := client.ReadPairing(home.ClientDir())
	require.NoError(t, err)
	assert.Equal(t, want, kept)
	key, err := machineKeys(home).PublicKey(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "laptop", j.asked.Load().GetMachineName())
	assert.Equal(t, key, j.asked.Load().GetPublicKey())
	info, err := os.Stat(home.Dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	// The server now knows the machine, which reaches its routes.
	n.pair(t, machineKeys(home))
	n.pending.Store(false)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	_, err = c.GetVersion(t.Context(), &rememberv1.GetVersionRequest{})
	require.NoError(t, err)
}

func TestJoinSpeaksProtobufWhenToldTo(t *testing.T) {
	home := newHome(t)
	_, code := newJoining(t, &joiner{answer: welcome}, http.NotFoundHandler())

	_, err := client.Join(t.Context(), home, machineKeys(home), code, "laptop", client.WithProtobuf())

	require.NoError(t, err)
}

func TestJoinSendsTheCodeToNoServerWithoutThePinnedKey(t *testing.T) {
	home := newHome(t)
	j := &joiner{answer: welcome}
	n, _ := newJoining(t, j, http.NotFoundHandler())

	_, err := client.Join(t.Context(), home, machineKeys(home), encodeCode(t, aCode(n.url, sha256.Sum256([]byte("another key")))), "laptop")

	require.ErrorIs(t, err, transport.ErrUnpinnedServer)
	assert.Nil(t, j.asked.Load(), "the secret never left")
	assert.NoFileExists(t, filepath.Join(home.ClientDir(), client.PairingFile))
}

func TestJoinIsRefusedByAServerThatLetsNoMachineJoin(t *testing.T) {
	home := newHome(t)
	j := &joiner{answer: welcome}
	n, code := newJoining(t, j, http.NotFoundHandler())
	n.pending.Store(false)

	_, err := client.Join(t.Context(), home, machineKeys(home), code, "laptop")

	require.ErrorIs(t, err, client.ErrPairingRefused)
	require.NotErrorIs(t, err, client.ErrUnreachable)
	assert.Nil(t, j.asked.Load())
	assert.NoFileExists(t, filepath.Join(home.ClientDir(), client.PairingFile))
}

func TestJoinTellsWhyTheServerRefusedIt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		code     *rememberv1.PairingCode
		answer   http.HandlerFunc
		sentinel error
	}{
		{
			name: "a wrong secret", code: &rememberv1.PairingCode{Secret: bytes.Repeat([]byte{8}, client.SecretSize)},
			answer: welcome, sentinel: client.ErrPairingRefused,
		},
		{name: "another code", code: &rememberv1.PairingCode{CodeId: "code-2"}, answer: welcome, sentinel: client.ErrPairingRefused},
		{
			name: "too many joins",
			answer: func(w http.ResponseWriter, r *http.Request) {
				writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "try later")
			},
			sentinel: client.ErrRateLimited,
		},
		{
			name:     "a refusal without an error",
			answer:   func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
			sentinel: client.ErrPairingRefused,
		},
		{
			name: "an answer without the machine",
			answer: func(w http.ResponseWriter, r *http.Request) {
				writeMessage(w, r, http.StatusOK, &rememberv1.JoinResponse{Person: &rememberv1.Person{Id: 1}})
			},
			sentinel: client.ErrUnexpectedAnswer,
		},
	} {
		home := newHome(t)
		n, _ := newJoining(t, &joiner{answer: tc.answer}, http.NotFoundHandler())
		code := aCode(n.url, n.pin(t))
		code.CodeId = cmp.Or(tc.code.GetCodeId(), code.GetCodeId())
		if tc.code.GetSecret() != nil {
			code.Secret = tc.code.GetSecret()
		}

		_, err := client.Join(t.Context(), home, machineKeys(home), encodeCode(t, code), "laptop")

		require.ErrorIs(t, err, tc.sentinel, tc.name)
		assert.NoFileExists(t, filepath.Join(home.ClientDir(), client.PairingFile), tc.name)
	}
}

func TestJoinOverCloudflareSendsNothing(t *testing.T) {
	home := newHome(t)
	code := &rememberv1.PairingCode{
		Address: "https://memory.example.com", Mode: rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE, CodeId: "code-1", Secret: secret,
	}

	_, err := client.Join(t.Context(), home, machineKeys(home), encodeCode(t, code), "laptop")

	require.ErrorIs(t, err, client.ErrUnsupportedMode)
	assert.Contains(t, err.Error(), "cloudflare")
	assert.NoDirExists(t, home.ClientDir(), "no key made")
}

func TestJoinRefusesATextThatIsNoCode(t *testing.T) {
	_, err := client.Join(t.Context(), newHome(t), keystoremocks.NewKeyStore(t), "remember1:the secret", "laptop")

	require.ErrorIs(t, err, client.ErrInvalidCode)
	assert.NotContains(t, err.Error(), "the secret")
}

func TestJoinOfAServerThatDoesNotListenIsUnreachable(t *testing.T) {
	home := newHome(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := ln.Addr().String()
	require.NoError(t, ln.Close())

	_, err = client.Join(t.Context(), home, machineKeys(home), encodeCode(t, aCode("https://"+address, sha256.Sum256([]byte("key")))), "laptop")

	require.ErrorIs(t, err, client.ErrUnreachable)
}

func TestJoinNeedsTheKeyOfTheMachine(t *testing.T) {
	home := newHome(t)
	_, code := newJoining(t, &joiner{answer: welcome}, http.NotFoundHandler())
	keys := keystoremocks.NewKeyStore(t)
	keys.EXPECT().PublicKey(mock.Anything).Return(nil, keystore.ErrKeyExposed)

	_, err := client.Join(t.Context(), home, keys, code, "laptop")

	require.ErrorIs(t, err, keystore.ErrKeyExposed)
}

func TestJoinNeedsAHomeItCanKeepThePairingIn(t *testing.T) {
	_, code := newJoining(t, &joiner{answer: welcome}, http.NotFoundHandler())

	_, relative := client.Join(t.Context(), config.Home{Dir: "remember"}, keystoremocks.NewKeyStore(t), code, "laptop")

	home := newHome(t)
	// The folder of the client is a file, where the key, kept apart, is not.
	require.NoError(t, os.WriteFile(home.ClientDir(), nil, 0o600))
	keys := machineKeys(config.Home{Dir: t.TempDir()})
	_, unkept := client.Join(t.Context(), home, keys, code, "laptop")

	require.ErrorIs(t, relative, config.ErrInvalidHome)
	require.ErrorContains(t, unkept, "keep the pairing")
}

func TestJoinPresentsTheCertificateOfTheKeyItSends(t *testing.T) {
	home := newHome(t)
	j := &joiner{answer: welcome}
	_, code := newJoining(t, j, http.NotFoundHandler())
	real := machineKeys(home)
	cert, err := real.Certificate(t.Context())
	require.NoError(t, err)
	// A machine that sends a key other than the one of its certificate.
	keys := keystoremocks.NewKeyStore(t)
	keys.EXPECT().PublicKey(mock.Anything).Return([]byte("another key"), nil)
	keys.EXPECT().Certificate(mock.Anything).Return(cert, nil)

	_, err = client.Join(t.Context(), home, keys, code, "laptop")

	require.ErrorIs(t, err, client.ErrPairingRefused)
	var answered *client.Error
	require.ErrorAs(t, err, &answered)
	assert.Equal(t, http.StatusUnauthorized, answered.Status)
}

func TestEnrollLeavesThePairingToItsCaller(t *testing.T) {
	home := newHome(t)
	j := &joiner{answer: welcome}
	n, code := newJoining(t, j, http.NotFoundHandler())

	got, err := client.Enroll(t.Context(), machineKeys(home), code, "laptop")

	require.NoError(t, err)
	assert.Equal(t, n.url, got.Server)
	assert.Equal(t, "ada", got.Person.Name)
	assert.NoFileExists(t, filepath.Join(home.ClientDir(), client.PairingFile))
	key, err := machineKeys(home).PublicKey(t.Context())
	require.NoError(t, err)
	assert.Equal(t, key, j.asked.Load().GetPublicKey())
}

func TestEnrollRefusesACodeOfAnotherMode(t *testing.T) {
	home := newHome(t)
	code := aCode("https://memory.example.com", sha256.Sum256([]byte("a key")))
	code.Mode = rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE

	_, err := client.Enroll(t.Context(), machineKeys(home), encodeCode(t, code), "laptop")

	require.ErrorIs(t, err, client.ErrUnsupportedMode)
	assert.NoDirExists(t, home.ClientDir(), "nothing is made for a code refused")
}
