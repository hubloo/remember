package client_test

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
)

// aPairing is the pairing of a machine with a server of the tests.
func aPairing() client.Pairing {
	return client.Pairing{
		Server:    "https://memory.example.com:7444",
		Mode:      config.NetworkMTLS,
		ServerKey: sha256.Sum256([]byte("the key of the server")),
		Machine:   client.Machine{ID: 2, Name: "laptop"},
		Person:    client.Person{ID: 1, Name: "ada"},
		JoinedAt:  time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC),
	}
}

func TestAPairingWrittenIsReadAsItWas(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")

	require.NoError(t, client.WritePairing(dir, aPairing()))
	got, err := client.ReadPairing(dir)

	require.NoError(t, err)
	assert.Equal(t, aPairing(), got)
}

func TestAPairingIsReadableByItsOwnerAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")

	require.NoError(t, client.WritePairing(dir, aPairing()))

	folder, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), folder.Mode().Perm())
	file, err := os.Stat(filepath.Join(dir, client.PairingFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), file.Mode().Perm())
}

func TestAPairingNarrowsAFolderOpenToOthers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o755))

	require.NoError(t, client.WritePairing(dir, aPairing()))

	folder, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), folder.Mode().Perm())
}

func TestAPairingReplacesTheOneBeforeWhole(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, client.WritePairing(dir, aPairing()))
	next := aPairing()
	next.Server, next.Machine.ID, next.JoinedAt = "https://other.example.com", 9, time.Time{}

	require.NoError(t, client.WritePairing(dir, next))

	got, err := client.ReadPairing(dir)
	require.NoError(t, err)
	assert.Equal(t, next, got)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "no temporary file left")
	assert.Equal(t, client.PairingFile, entries[0].Name())
}

func TestTheFileOfAPairingNamesItsParts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")

	require.NoError(t, client.WritePairing(dir, aPairing()))

	data, err := os.ReadFile(filepath.Join(dir, client.PairingFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"server": "https://memory.example.com:7444",
		"mode": "mtls",
		"server_key": "`+transport.Fingerprint(sha256.Sum256([]byte("the key of the server"))).String()+`",
		"machine": {"id": 2, "name": "laptop"},
		"person": {"id": 1, "name": "ada"},
		"joined_at": "2026-12-05T09:30:00Z"
	}`, string(data))
}

func TestAMachineWithoutAPairingIsNotPaired(t *testing.T) {
	for name, dir := range map[string]string{
		"no folder":  filepath.Join(t.TempDir(), "client"),
		"no pairing": t.TempDir(),
	} {
		_, err := client.ReadPairing(dir)

		require.ErrorIs(t, err, client.ErrNotPaired, name)
	}
}

func TestAPairingOthersCanWriteIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, client.WritePairing(dir, aPairing()))
	file := filepath.Join(dir, client.PairingFile)

	require.NoError(t, os.Chmod(file, 0o622))
	_, fileErr := client.ReadPairing(dir)
	require.NoError(t, os.Chmod(file, 0o644))
	_, readable := client.ReadPairing(dir)
	require.NoError(t, os.Chmod(dir, 0o777))
	_, folderErr := client.ReadPairing(dir)

	require.ErrorIs(t, fileErr, client.ErrPairingExposed)
	require.NoError(t, readable, "a pairing holds no secret")
	require.ErrorIs(t, folderErr, client.ErrPairingExposed)
}

func TestAPairingOfAnotherUserIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, client.WritePairing(dir, aPairing()))
	client.SetUserID(t, os.Getuid()+1)

	_, err := client.ReadPairing(dir)

	require.ErrorIs(t, err, client.ErrPairingExposed)
}

func TestAPairingThatIsNoFileIsRefused(t *testing.T) {
	linked := filepath.Join(t.TempDir(), "client")
	require.NoError(t, client.WritePairing(linked, aPairing()))
	link := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(linked, client.PairingFile), filepath.Join(link, client.PairingFile)))
	folder := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(folder, client.PairingFile), 0o700))
	// A pipe without a writer, which a read would wait on forever.
	pipe := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(pipe, client.PairingFile), 0o600))

	for name, dir := range map[string]string{"a link": link, "a folder": folder, "a pipe": pipe} {
		_, err := client.ReadPairing(dir)

		require.ErrorIs(t, err, client.ErrInvalidPairing, name)
	}
}

func TestAPairingItCannotReadIsInvalid(t *testing.T) {
	valid := `"server": "https://memory.example.com", "mode": "mtls", "server_key": "` +
		transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `"`
	for name, content := range map[string]string{
		"not JSON":        "server: https://memory.example.com",
		"too large":       `{"server": "` + strings.Repeat("a", 64<<10) + `"}`,
		"no server key":   `{"server": "https://memory.example.com", "mode": "mtls", "machine": {"id": 2}, "person": {"id": 1}}`,
		"a wrong key":     `{"server": "https://memory.example.com", "mode": "mtls", "server_key": "abc", "machine": {"id": 2}, "person": {"id": 1}}`,
		"no machine":      `{` + valid + `, "person": {"id": 1}}`,
		"no person":       `{` + valid + `, "machine": {"id": 2}}`,
		"another mode":    `{"server": "https://memory.example.com", "mode": "tls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"plain http":      `{"server": "http://memory.example.com", "mode": "mtls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"no host":         `{"server": "https://", "mode": "mtls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"not a URL":       `{"server": "https://memory.example.com:port", "mode": "mtls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"a query":         `{"server": "https://memory.example.com/?a=b", "mode": "mtls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"a user":          `{"server": "https://ada@memory.example.com", "mode": "mtls", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
		"an unknown mode": `{"server": "https://memory.example.com", "mode": "", "server_key": "` + transport.Fingerprint(sha256.Sum256([]byte("key"))).String() + `", "machine": {"id": 2}, "person": {"id": 1}}`,
	} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, client.PairingFile), []byte(content), 0o600))

		_, err := client.ReadPairing(dir)

		require.ErrorIs(t, err, client.ErrInvalidPairing, name)
	}
}

func TestAPairingThroughCloudflareIsNotSpokenYet(t *testing.T) {
	p := aPairing()
	p.Mode = config.NetworkCloudflare

	err := client.WritePairing(t.TempDir(), p)

	require.ErrorIs(t, err, client.ErrUnsupportedMode)
}

func TestAPairingThatMissesAPartIsNotWritten(t *testing.T) {
	for name, change := range map[string]func(*client.Pairing){
		"no server":  func(p *client.Pairing) { p.Server = "" },
		"no key":     func(p *client.Pairing) { p.ServerKey = transport.Fingerprint{} },
		"no machine": func(p *client.Pairing) { p.Machine.ID = 0 },
		"no person":  func(p *client.Pairing) { p.Person.ID = 0 },
	} {
		p := aPairing()
		change(&p)
		dir := t.TempDir()

		err := client.WritePairing(dir, p)

		require.ErrorIs(t, err, client.ErrInvalidPairing, name)
		assert.NoFileExists(t, filepath.Join(dir, client.PairingFile), name)
	}
}

func TestAPairingIsNotWrittenWhereNoFolderCanBe(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "client")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	err := client.WritePairing(file, aPairing())

	require.Error(t, err)
}
