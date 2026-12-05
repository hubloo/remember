// Package file keeps the key of a machine in a folder only its owner reads: the key, a P-256
// private key in PKCS #8 written in PEM (key.pem, 0600), and its self-signed certificate
// (cert.pem), each made once.
package file

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/hubloo/remember/internal/keystore"
)

// The files of the folder of the key.
const (
	// KeyFile holds the key, readable by its owner alone.
	KeyFile = "key.pem"
	// CertificateFile holds the self-signed certificate of the key.
	CertificateFile = "cert.pem"
)

// The types of the PEM blocks of the files.
const (
	keyType         = "PRIVATE KEY"
	certificateType = "CERTIFICATE"
)

// maxFileSize bounds what is read of a file of the folder: a P-256 key or its certificate in PEM is
// a few hundred bytes.
const maxFileSize = 16 << 10

// The validity of a certificate: from the epoch to the date RFC 5280 gives a certificate with no
// expiration, since only its key counts. Fixed dates keep a certificate valid whatever the clocks of
// the machines say.
var (
	notBefore = time.Unix(0, 0).UTC()
	notAfter  = time.Date(9999, time.December, 31, 23, 59, 59, 0, time.UTC)
)

type file struct {
	dir string
	// readOnly says the key is read alone: neither it nor its certificate is ever made.
	readOnly bool

	// mu guards loaded, read or made by the first call that succeeds and kept for the life of the
	// process: concurrent first calls agree on one key.
	mu     sync.Mutex
	loaded *loaded
}

// loaded is the key of the folder and what is derived from it once.
type loaded struct {
	key         *ecdsa.PrivateKey
	public      []byte
	certificate []byte
}

// New returns the KeyStore whose key lives in the folder dir, made with its certificate when they
// do not exist yet.
func New(dir string) keystore.KeyStore {
	return &file{dir: dir}
}

// NewReadOnly returns the KeyStore whose key lives in the folder dir, read alone, as the doctor
// reads it: it writes nothing, and fails with keystore.ErrNoKey when the key is not there. A
// certificate missing beside the key is made in memory alone.
func NewReadOnly(dir string) keystore.KeyStore {
	return &file{dir: dir, readOnly: true}
}

func (f *file) PublicKey(context.Context) ([]byte, error) {
	l, err := f.load()
	if err != nil {
		return nil, err
	}
	return bytes.Clone(l.public), nil
}

func (f *file) Certificate(context.Context) (tls.Certificate, error) {
	l, err := f.load()
	if err != nil {
		return tls.Certificate{}, err
	}
	der := bytes.Clone(l.certificate)
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse the certificate: %w", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: l.key, Leaf: leaf}, nil
}

// load returns the key and its certificate, read or made once.
func (f *file) load() (*loaded, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loaded != nil {
		return f.loaded, nil
	}
	if err := checkDir(f.dir); err != nil {
		return nil, err
	}
	key, err := f.loadKey()
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("encode the public key: %w", err)
	}
	certificate, err := f.loadCertificate(key, public)
	if err != nil {
		return nil, err
	}
	f.loaded = &loaded{key: key, public: public, certificate: certificate}
	return f.loaded, nil
}

// loadKey reads the key, making it when its file does not exist yet, unless it is read alone.
func (f *file) loadKey() (*ecdsa.PrivateKey, error) {
	path := filepath.Join(f.dir, KeyFile)
	key, err := readKey(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}
	if f.readOnly {
		return nil, fmt.Errorf("%s is not there: %w", path, keystore.ErrNoKey)
	}
	if err := f.createKey(path); err != nil {
		return nil, err
	}
	return readKey(path)
}

// readKey reads the key at path, refused when others than its owner can read it.
func readKey(path string) (*ecdsa.PrivateKey, error) {
	data, err := readFile(path, "key", func(info fs.FileInfo) error {
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			return fmt.Errorf("%s has the mode %04o, open to others than its owner, where a key has 0600: %w", path, perm, keystore.ErrKeyExposed)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return parseKey(path, data)
}

// readFile reads the file at path, what it holds named by what in the errors, opened once: a link
// is refused rather than followed, since each file is the file of its folder and nothing else, and
// so is anything but a plain file, a FIFO among them without waiting on it, and a file larger than
// maxFileSize. check, given what was opened, refuses it before it is read.
func readFile(path, what string, check func(fs.FileInfo) error) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the path comes from the configuration
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s is a symbolic link: %w", path, keystore.ErrInvalidKey)
	}
	if err != nil {
		return nil, fmt.Errorf("open the %s: %w", what, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect the %s: %w", what, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no file: %w", path, keystore.ErrInvalidKey)
	}
	if err := check(info); err != nil {
		return nil, err
	}
	if info.Size() > maxFileSize {
		return nil, fmt.Errorf("%s holds %d bytes, more than a %s: %w", path, info.Size(), what, keystore.ErrInvalidKey)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize))
	if err != nil {
		return nil, fmt.Errorf("read the %s: %w", what, err)
	}
	return data, nil
}

// parseKey returns the P-256 key data holds in PKCS #8 PEM, and nothing after it.
func parseKey(path string, data []byte) (*ecdsa.PrivateKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != keyType || len(bytes.TrimSpace(rest)) != 0 {
		return nil, fmt.Errorf("%s holds no PEM private key: %w", path, keystore.ErrInvalidKey)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s holds no PKCS #8 private key: %w", path, keystore.ErrInvalidKey)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%s holds no P-256 key: %w", path, keystore.ErrInvalidKey)
	}
	return key, nil
}

// checkDir refuses the folder of the key when it exists open to others than its owner: whoever can
// write in it could put a key of their own in place of the machine's.
func checkDir(dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect the folder of the key: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is no folder", dir)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("%s has the mode %04o, open to others than its owner, where the folder of a key has 0700: %w", dir, perm, keystore.ErrKeyExposed)
	}
	return nil
}

// createKey makes a new key and links it into place: the link fails when another process made the
// key meanwhile, so a key is never overwritten nor seen half written.
func (f *file) createKey(path string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("make the key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("encode the key: %w", err)
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return fmt.Errorf("create the folder of the key: %w", err)
	}
	// Another process may have made the folder meanwhile.
	if err := checkDir(f.dir); err != nil {
		return err
	}
	// The folder may be new: its own entry reaches the disk with its parent.
	if err := syncDir(filepath.Dir(f.dir)); err != nil {
		return err
	}
	tmp, err := writeTemp(f.dir, pem.EncodeToMemory(&pem.Block{Type: keyType, Bytes: der}))
	if err != nil {
		return fmt.Errorf("write the key: %w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("store the key: %w", err)
	}
	// Linked here or by another process, maybe not synced yet: the key read next must survive a
	// power loss as much as one made here.
	return syncDir(f.dir)
}

// loadCertificate reads the certificate of key, making it when its file does not exist yet or
// holds anything else: it carries nothing but the key, so a new one loses nothing, and one made for
// a key read alone stays in memory. Like the key, it is refused when it is a link, anything but a
// plain file, or too large.
func (f *file) loadCertificate(key *ecdsa.PrivateKey, public []byte) ([]byte, error) {
	path := filepath.Join(f.dir, CertificateFile)
	data, err := readFile(path, "certificate", func(fs.FileInfo) error { return nil })
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if der, ok := certificateOf(data, public); ok {
		return der, nil
	}
	der, err := certify(key)
	if err != nil || f.readOnly {
		return der, err
	}
	tmp, err := writeTemp(f.dir, pem.EncodeToMemory(&pem.Block{Type: certificateType, Bytes: der}))
	if err != nil {
		return nil, fmt.Errorf("write the certificate: %w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	// Processes that race here each put a certificate of the same key: whichever stays serves.
	if err := os.Rename(tmp, path); err != nil {
		return nil, fmt.Errorf("store the certificate: %w", err)
	}
	if err := syncDir(f.dir); err != nil {
		return nil, err
	}
	return der, nil
}

// certificateOf returns the DER of the certificate data holds in PEM, when it is the certificate of
// the key whose SubjectPublicKeyInfo is public.
func certificateOf(data, public []byte) ([]byte, bool) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != certificateType || len(bytes.TrimSpace(rest)) != 0 {
		return nil, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !bytes.Equal(cert.RawSubjectPublicKeyInfo, public) {
		return nil, false
	}
	return block.Bytes, true
}

// certify makes a self-signed certificate of key, fit for both ends of TLS.
func certify(key *ecdsa.PrivateKey) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, fmt.Errorf("make the serial of the certificate: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "remember"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("make the certificate: %w", err)
	}
	return der, nil
}

// writeTemp writes data to a new temporary file of dir, readable by its owner alone and synced, and
// returns its path for the caller to put in place.
func writeTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create a temporary file: %w", err)
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("write a temporary file: %w", err)
	}
	return tmp.Name(), nil
}

// syncDir flushes the entries of a folder: without it, a power loss right after a link could lose
// a key the server already knows the machine by.
func syncDir(dir string) error {
	d, err := os.Open(filepath.Clean(dir))
	if err != nil {
		return fmt.Errorf("open the folder of the key: %w", err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil {
		return fmt.Errorf("sync the folder of the key: %w", err)
	}
	return nil
}
