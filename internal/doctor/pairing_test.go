package doctor_test

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/transport"
)

// pair pairs the machine of home with a server of the tests, joined at joined.
func pair(t *testing.T, home config.Home, joined time.Time) {
	t.Helper()
	p := client.Pairing{
		Server:    "https://memory.example.com:7444",
		Mode:      config.NetworkMTLS,
		ServerKey: sha256.Sum256([]byte("the key of the server")),
		Machine:   client.Machine{ID: 2, Name: "laptop"},
		Person:    client.Person{ID: 1, Name: "ada"},
		JoinedAt:  joined,
	}
	require.NoError(t, client.WritePairing(home.ClientDir(), p))
}

// serve makes home the home of a server, with its database.
func serve(t *testing.T, home config.Home) {
	t.Helper()
	require.NoError(t, os.WriteFile(home.Database(), nil, 0o600))
}

func TestPairingCheckSaysTheServerOfThePairing(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Date(2026, 12, 5, 9, 30, 0, 0, time.Local))
	check := doctor.NewPairingCheck(home)

	result := check.Run(t.Context())

	assert.Equal(t, "pairing", check.Name())
	assert.Equal(t, doctor.OK("paired with https://memory.example.com:7444 as the machine laptop, since 5 Dec 2026"), result)
}

func TestPairingCheckPassesAPairingWithoutADate(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.OK("paired with https://memory.example.com:7444 as the machine laptop"), result)
}

func TestPairingCheckPassesTheMachineOfTheServer(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	serve(t, home)

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.OK("this machine is paired with no other server: its commands reach the server it runs"), result)
}

func TestPairingCheckWarnsOfAMachineWithoutAServer(t *testing.T) {
	t.Parallel()

	result := doctor.NewPairingCheck(newHome(t)).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "paired with no server")
	assert.Contains(t, result.Fix, "remember join <code>")
	assert.Contains(t, result.Fix, "remember install")
}

func TestPairingCheckWarnsOfAMachineWithoutAServerWhoseSocketDoesNotFitWithoutTheInstall(t *testing.T) {
	t.Parallel()

	result := doctor.NewPairingCheck(longHome(t)).Run(t.Context())

	assert.Equal(t, doctor.StatusWarn, result.Status)
	assert.Contains(t, result.Finding, "paired with no server")
	assert.Contains(t, result.Fix, "remember join <code>")
	assert.NotContains(t, result.Fix, "remember install", "the install refuses the home")
}

func TestPairingCheckFailsAPairingOthersCanWrite(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	pair(t, home, time.Time{})
	file := filepath.Join(home.ClientDir(), client.PairingFile)
	require.NoError(t, os.Chmod(file, 0o666))

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "PAIRING_EXPOSED")
	assert.Contains(t, result.Fix, "`chmod 600 "+file+"`")
}

func TestPairingCheckFailsAPairingItCannotRead(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte("{"), 0o600))

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "INVALID_PAIRING")
	assert.Equal(t, "join the server again: `remember join <code>`, with a code `remember pair` makes on the server", result.Fix)
}

func TestPairingCheckFailsAPairingThatCannotBeOpened(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	file := filepath.Join(home.ClientDir(), client.PairingFile)
	require.NoError(t, os.WriteFile(file, []byte("{}"), 0o000))

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "the pairing cannot be read")
	assert.Contains(t, result.Fix, file)
}

func TestPairingCheckFailsAModeThisRememberDoesNotSpeak(t *testing.T) {
	t.Parallel()
	home := newHome(t)
	key := transport.Fingerprint(sha256.Sum256([]byte("the key of the server"))).String()
	pairing := `{"server":"https://memory.example.com","mode":"cloudflare","server_key":"` + key +
		`","machine":{"id":2,"name":"laptop"},"person":{"id":1,"name":"ada"}}`
	require.NoError(t, os.WriteFile(filepath.Join(home.ClientDir(), client.PairingFile), []byte(pairing), 0o600))

	result := doctor.NewPairingCheck(home).Run(t.Context())

	assert.Equal(t, doctor.StatusFail, result.Status)
	assert.Contains(t, result.Finding, "UNSUPPORTED_MODE")
}
