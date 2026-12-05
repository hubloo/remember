package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
)

// PairingFile is the file of the pairing in the folder of the client.
const PairingFile = "pairing.json"

// maxPairing bounds what is read of a pairing file: it holds a few hundred bytes.
const maxPairing = 64 << 10

// userID returns the user the client runs as, who owns its pairing and the server it reaches over
// the socket.
var userID = os.Getuid

var (
	// ErrNotPaired is returned by ReadPairing when this machine is paired with no server: its
	// commands reach the server of the machine itself.
	ErrNotPaired = errors.New("NOT_PAIRED")
	// ErrInvalidPairing is returned for a pairing the client cannot read or keep: not a file, not
	// JSON, or a field missing or wrong.
	ErrInvalidPairing = errors.New("INVALID_PAIRING")
	// ErrPairingExposed is returned for a pairing file, or its folder, that others than its owner
	// can write: whoever could write it could send the machine to a server of their own.
	ErrPairingExposed = errors.New("PAIRING_EXPOSED")
	// ErrUnsupportedMode is returned for a server reached in a mode this client does not speak:
	// mtls is the one it speaks.
	ErrUnsupportedMode = errors.New("UNSUPPORTED_MODE")
)

// Pairing is the pairing of this machine with its server: what `remember join` keeps in the
// folder of the client, and every command reads to reach the server.
type Pairing struct {
	// Server is the address the machine reaches the server at, its public URL:
	// https://memory.example.com:7444.
	Server string
	// Mode is how the machine reaches it: config.NetworkMTLS.
	Mode config.NetworkMode
	// ServerKey is the fingerprint of the key of the server, which the machine pinned when it
	// joined: it talks to no server that does not hold that key.
	ServerKey transport.Fingerprint
	// Machine is this machine, as the server knows it.
	Machine Machine
	// Person is the person this machine acts for.
	Person Person
	// JoinedAt is when the machine joined; zero when the server did not say.
	JoinedAt time.Time
}

// Machine is a machine paired with the server.
type Machine struct {
	ID   uint64
	Name string
}

// Person is someone whose memory the server keeps.
type Person struct {
	ID   uint64
	Name string
}

// pairingFile is a Pairing as its file holds it.
type pairingFile struct {
	Server    string        `json:"server"`
	Mode      string        `json:"mode"`
	ServerKey string        `json:"server_key"`
	Machine   namedIdentity `json:"machine"`
	Person    namedIdentity `json:"person"`
	JoinedAt  *time.Time    `json:"joined_at,omitempty"`
}

type namedIdentity struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
}

// ReadPairing returns the pairing in the folder dir, ErrNotPaired when it holds none. It refuses
// a pairing that is no file, a link to one among them, and one of another user, or that others
// than its owner can write (ErrPairingExposed).
func ReadPairing(dir string) (Pairing, error) {
	path := filepath.Join(dir, PairingFile)
	// A pipe opens at once without a writer, for checkExposed to refuse it rather than wait.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the path comes from the configuration
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Pairing{}, ErrNotPaired
	case errors.Is(err, syscall.ELOOP):
		return Pairing{}, fmt.Errorf("%w: %s is a symbolic link", ErrInvalidPairing, path)
	case err != nil:
		return Pairing{}, fmt.Errorf("open the pairing: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := checkExposed(dir, f); err != nil {
		return Pairing{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPairing+1))
	if err != nil {
		return Pairing{}, fmt.Errorf("read the pairing: %w", err)
	}
	if len(data) > maxPairing {
		return Pairing{}, fmt.Errorf("%w: %s holds more than %d bytes", ErrInvalidPairing, path, maxPairing)
	}
	var file pairingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return Pairing{}, fmt.Errorf("%w: %s is no JSON object of a pairing", ErrInvalidPairing, path)
	}
	p, err := file.pairing()
	if err != nil {
		return Pairing{}, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// checkExposed refuses the pairing file f, or its folder dir, when it is no regular file, when it
// belongs to another user than the one the client runs as, or when others than its owner can
// write it.
func checkExposed(dir string, f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("inspect the pairing: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is no file", ErrInvalidPairing, f.Name())
	}
	if err := checkOwned(f.Name(), info, "a pairing has 0600"); err != nil {
		return err
	}
	folder, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspect the folder of the pairing: %w", err)
	}
	return checkOwned(dir, folder, "the folder of a pairing has 0700")
}

// checkOwned refuses path, of info, when it belongs to another user than the one the client runs
// as, or when others than its owner can write it, where mode says what it should be.
func checkOwned(path string, info os.FileInfo, mode string) error {
	uid := userID()
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int64(st.Uid) != int64(uid) {
		return fmt.Errorf("%w: %s belongs to another user than %d, the one remember runs as", ErrPairingExposed, path, uid)
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%w: %s has the mode %04o, which others than its owner can write, where %s", ErrPairingExposed, path, perm, mode)
	}
	return nil
}

// pairing returns the Pairing the file holds, refusing one that misses a field or holds a wrong
// one.
func (f pairingFile) pairing() (Pairing, error) {
	key, err := transport.ParseFingerprint(f.ServerKey)
	if err != nil {
		return Pairing{}, fmt.Errorf("%w: server_key is no fingerprint", ErrInvalidPairing)
	}
	p := Pairing{
		Server:    f.Server,
		Mode:      config.NetworkMode(f.Mode),
		ServerKey: key,
		Machine:   Machine(f.Machine),
		Person:    Person(f.Person),
	}
	if f.JoinedAt != nil {
		p.JoinedAt = *f.JoinedAt
	}
	if err := p.validate(); err != nil {
		return Pairing{}, err
	}
	return p, nil
}

// validate refuses a pairing that misses a field or holds a wrong one.
func (p Pairing) validate() error {
	if err := checkServer(p.Server); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPairing, err)
	}
	switch {
	case p.Mode == config.NetworkCloudflare:
		return fmt.Errorf("%w: the server is reached through %s, and this remember speaks %s alone", ErrUnsupportedMode, p.Mode, config.NetworkMTLS)
	case p.Mode != config.NetworkMTLS:
		return fmt.Errorf("%w: the mode %q is not %s", ErrInvalidPairing, p.Mode, config.NetworkMTLS)
	case p.ServerKey == transport.Fingerprint{}:
		return fmt.Errorf("%w: no key of the server is pinned", ErrInvalidPairing)
	case p.Machine.ID == 0:
		return fmt.Errorf("%w: no machine", ErrInvalidPairing)
	case p.Person.ID == 0:
		return fmt.Errorf("%w: no person", ErrInvalidPairing)
	}
	return nil
}

// checkServer refuses an address of a server that is not an https URL with a host and nothing
// past its path. It never quotes the address, which a pairing code may have carried.
func checkServer(server string) error {
	u, err := url.Parse(server)
	switch {
	case err != nil:
		return errors.New("the address of the server is no URL")
	case u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return errors.New("the address of the server is no https://host[:port] URL")
	}
	return nil
}

// WritePairing keeps p in the folder dir, readable by its owner alone, in a folder made for its
// owner alone: written whole in a file of its own, then put in place of the one before, so that a
// command never reads half of it.
func WritePairing(dir string, p Pairing) error {
	if err := p.validate(); err != nil {
		return err
	}
	file := pairingFile{
		Server:    p.Server,
		Mode:      string(p.Mode),
		ServerKey: p.ServerKey.String(),
		Machine:   namedIdentity(p.Machine),
		Person:    namedIdentity(p.Person),
	}
	if !p.JoinedAt.IsZero() {
		joined := p.JoinedAt.UTC()
		file.JoinedAt = &joined
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the pairing: %w", err)
	}
	if err := makeDir(dir); err != nil {
		return err
	}
	tmp, err := writeTemp(dir, append(data, '\n'))
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Rename(tmp, filepath.Join(dir, PairingFile)); err != nil {
		return fmt.Errorf("put the pairing in place: %w", err)
	}
	return syncDir(dir)
}

// makeDir creates the folder of the pairing for its owner alone, and narrows one that exists with
// a wider mode.
func makeDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the folder of the pairing: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("inspect the folder of the pairing: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is no folder", ErrInvalidPairing, dir)
	}
	if info.Mode().Perm() == 0o700 {
		return nil
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a folder, which its owner must open
		return fmt.Errorf("narrow the folder of the pairing to its owner: %w", err)
	}
	return nil
}

// writeTemp writes data to a new temporary file of dir, readable by its owner alone and synced, and
// returns its path for the caller to put in place.
func writeTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".pairing-*")
	if err != nil {
		return "", fmt.Errorf("create a temporary pairing: %w", err)
	}
	_, err = io.Copy(tmp, bytes.NewReader(data))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("write a temporary pairing: %w", err)
	}
	return tmp.Name(), nil
}

// syncDir flushes the entries of a folder, so that the pairing put in place survives a power loss.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("open the folder of the pairing: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync the folder of the pairing: %w", err)
	}
	return nil
}
