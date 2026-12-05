package file_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/keystore/file"
	"github.com/hubloo/remember/internal/keystore/keystoretest"
)

func TestContract(t *testing.T) {
	keystoretest.Run(t, func(t *testing.T) keystore.KeyStore {
		return file.New(filepath.Join(t.TempDir(), "client"))
	})
}

func TestMakesTheKeyInAFolderOnlyItsOwnerReads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")

	_, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
	for _, name := range []string{file.KeyFile, file.CertificateFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err, name)
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), name)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}

func TestKeepsTheKeyAndItsCertificateForTheNextProcess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	first := file.New(dir)
	key, err := first.PublicKey(t.Context())
	require.NoError(t, err)
	cert, err := first.Certificate(t.Context())
	require.NoError(t, err)

	second := file.New(dir)
	again, err := second.PublicKey(t.Context())
	require.NoError(t, err)
	againCert, err := second.Certificate(t.Context())
	require.NoError(t, err)

	assert.Equal(t, key, again)
	assert.Equal(t, cert.Certificate, againCert.Certificate, "the certificate is made once and kept")
}

func TestStoresRacingToMakeTheKeyAgreeOnIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	const stores = 16
	keys := make([][]byte, stores)
	errs := make([]error, stores)
	var wg sync.WaitGroup
	for i := range stores {
		wg.Go(func() { keys[i], errs[i] = file.New(dir).PublicKey(t.Context()) })
	}
	wg.Wait()

	require.NoError(t, errors.Join(errs...))
	for _, key := range keys[1:] {
		assert.Equal(t, keys[0], key)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}

// keyDir returns a new folder for a key, its owner's alone.
func keyDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, os.Mkdir(dir, 0o700))
	return dir
}

// writeKey writes key in PKCS #8 PEM to the key file of dir.
func writeKey(t *testing.T, dir string, key any) {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600))
}

func TestReadsAKeyMadeElsewhere(t *testing.T) {
	dir := keyDir(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	writeKey(t, dir, key)

	got, err := file.New(dir).PublicKey(t.Context())

	require.NoError(t, err)
	want, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestRefusesAKeyOthersCanRead(t *testing.T) {
	dir := keyDir(t)
	_, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(filepath.Join(dir, file.KeyFile), 0o640))

	_, err = file.New(dir).PublicKey(t.Context())

	require.ErrorIs(t, err, keystore.ErrKeyExposed)
}

func TestRefusesAFileThatHoldsNoP256Key(t *testing.T) {
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	p256DER, err := x509.MarshalPKCS8PrivateKey(p256)
	require.NoError(t, err)
	valid := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p256DER})

	for name, write := range map[string]func(dir string){
		"not PEM": func(dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), []byte("not a key"), 0o600))
		},
		"another PEM type": func(dir string) {
			data := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: p256DER})
			require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), data, 0o600))
		},
		"something after the key": func(dir string) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), append(valid, "more"...), 0o600))
		},
		"not PKCS #8": func(dir string) {
			data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not der")})
			require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), data, 0o600))
		},
		"P-384": func(dir string) { writeKey(t, dir, p384) },
	} {
		dir := keyDir(t)
		write(dir)

		_, err := file.New(dir).PublicKey(t.Context())

		require.ErrorIs(t, err, keystore.ErrInvalidKey, name)
	}
}

func TestFailsWhenTheKeyCannotBeRead(t *testing.T) {
	dir := keyDir(t)
	_, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(filepath.Join(dir, file.KeyFile), 0o200))

	_, err = file.New(dir).Certificate(t.Context())

	require.ErrorContains(t, err, "open the key")
}

func TestFailsWhenTheFolderIsAFile(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(parent, nil, 0o600))

	_, err := file.New(parent).PublicKey(t.Context())

	require.ErrorContains(t, err, "is no folder")
}

func TestRefusesAFolderOthersCanAccess(t *testing.T) {
	for name, keep := range map[string]bool{"with its key": true, "before its key": false} {
		dir := filepath.Join(t.TempDir(), "client")
		if keep {
			_, err := file.New(dir).PublicKey(t.Context())
			require.NoError(t, err)
		} else {
			require.NoError(t, os.Mkdir(dir, 0o700))
		}
		require.NoError(t, os.Chmod(dir, 0o755))

		_, err := file.New(dir).PublicKey(t.Context())

		require.ErrorIs(t, err, keystore.ErrKeyExposed, name)
		require.ErrorContains(t, err, "0755", name)
		if !keep {
			assert.NoFileExists(t, filepath.Join(dir, file.KeyFile), "%s: no key made in it", name)
		}
	}
}

func TestRefusesAKeyThatIsASymbolicLink(t *testing.T) {
	elsewhere := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	writeKey(t, elsewhere, key)
	dir := keyDir(t)
	require.NoError(t, os.Symlink(filepath.Join(elsewhere, file.KeyFile), filepath.Join(dir, file.KeyFile)))

	_, err = file.New(dir).PublicKey(t.Context())

	require.ErrorIs(t, err, keystore.ErrInvalidKey)
	require.ErrorContains(t, err, "is a symbolic link")
}

func TestRefusesAFileTooLargeToBeAKey(t *testing.T) {
	dir := keyDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, file.KeyFile), make([]byte, 64<<10), 0o600))

	_, err := file.New(dir).PublicKey(t.Context())

	require.ErrorIs(t, err, keystore.ErrInvalidKey)
}

func TestRefusesAKeyThatIsAFIFOWithoutWaitingOnIt(t *testing.T) {
	dir := keyDir(t)
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, file.KeyFile), 0o600))
	errs := make(chan error, 1)

	go func() {
		_, err := file.New(dir).PublicKey(t.Context())
		errs <- err
	}()

	select {
	case err := <-errs:
		require.ErrorIs(t, err, keystore.ErrInvalidKey)
		require.ErrorContains(t, err, "is no file")
	case <-time.After(5 * time.Second):
		t.Fatal("the store waits on a FIFO")
	}
}

func TestRefusesACertificateThatIsALinkOrTooLarge(t *testing.T) {
	for name, plant := range map[string]func(t *testing.T, path string){
		"a symbolic link": func(t *testing.T, path string) {
			t.Helper()
			elsewhere := filepath.Join(t.TempDir(), file.CertificateFile)
			require.NoError(t, os.WriteFile(elsewhere, nil, 0o600))
			require.NoError(t, os.Symlink(elsewhere, path))
		},
		"too large": func(t *testing.T, path string) {
			t.Helper()
			require.NoError(t, os.WriteFile(path, make([]byte, 64<<10), 0o600))
		},
	} {
		dir := keyDir(t)
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		writeKey(t, dir, key)
		plant(t, filepath.Join(dir, file.CertificateFile))

		_, err = file.New(dir).Certificate(t.Context())

		require.ErrorIs(t, err, keystore.ErrInvalidKey, name)
	}
}

func TestFailsWhenTheFolderCannotBeCreated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locked")
	require.NoError(t, os.Mkdir(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := file.New(filepath.Join(dir, "client")).PublicKey(t.Context())

	require.ErrorContains(t, err, "create the folder of the key")
}

func TestFailsWhenTheFolderIsReadOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	require.NoError(t, os.Mkdir(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := file.New(dir).PublicKey(t.Context())

	require.ErrorContains(t, err, "write the key")
}

func TestFailsWhenTheKeyIsAFolder(t *testing.T) {
	dir := keyDir(t)
	require.NoError(t, os.Mkdir(filepath.Join(dir, file.KeyFile), 0o700))

	_, err := file.New(dir).PublicKey(t.Context())

	require.ErrorIs(t, err, keystore.ErrInvalidKey)
	require.ErrorContains(t, err, "is no file")
}

func TestMakesAgainACertificateThatDoesNotHoldTheKey(t *testing.T) {
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	otherDir := keyDir(t)
	writeKey(t, otherDir, other)
	_, err = file.New(otherDir).PublicKey(t.Context())
	require.NoError(t, err)
	foreign, err := os.ReadFile(filepath.Join(otherDir, file.CertificateFile))
	require.NoError(t, err)

	for name, garble := range map[string]func(own []byte) []byte{
		"not PEM":          func([]byte) []byte { return []byte("not a certificate") },
		"another PEM type": func([]byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte{1}}) },
		"not a certificate": func([]byte) []byte {
			return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1}})
		},
		"of another key":                func([]byte) []byte { return foreign },
		"its own, with something after": func(own []byte) []byte { return append(own, "more"...) },
		"empty":                         func([]byte) []byte { return nil },
	} {
		dir := keyDir(t)
		key, err := file.New(dir).PublicKey(t.Context())
		require.NoError(t, err)
		own, err := os.ReadFile(filepath.Join(dir, file.CertificateFile))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, file.CertificateFile), garble(own), 0o600))

		cert, err := file.New(dir).Certificate(t.Context())

		require.NoError(t, err, name)
		assert.Equal(t, key, cert.Leaf.RawSubjectPublicKeyInfo, name)
		stored, err := os.ReadFile(filepath.Join(dir, file.CertificateFile))
		require.NoError(t, err)
		block, _ := pem.Decode(stored)
		require.NotNil(t, block, name)
		assert.Equal(t, cert.Certificate[0], block.Bytes, "%s: the new certificate is kept", name)
	}
}

func TestFailsWhenTheCertificateCannotBeRead(t *testing.T) {
	dir := keyDir(t)
	_, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(filepath.Join(dir, file.CertificateFile), 0o200))

	_, err = file.New(dir).Certificate(t.Context())

	require.ErrorContains(t, err, "open the certificate")
}

func TestFailsWhenTheCertificateCannotBeWritten(t *testing.T) {
	dir := keyDir(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	writeKey(t, dir, key)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err = file.New(dir).Certificate(t.Context())

	require.ErrorContains(t, err, "write the certificate")
}

// snapshotOf returns the files under dir, by their path, with their modes and contents.
func snapshotOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data := ""
		if entry.Type().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			data = string(content)
		}
		files[path] = info.Mode().String() + " " + data
		return nil
	}))
	return files
}

func TestReadOnlyReadsTheKeyMadeBefore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	made, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)
	before := snapshotOf(t, dir)

	store := file.NewReadOnly(dir)
	key, err := store.PublicKey(t.Context())
	require.NoError(t, err)
	cert, err := store.Certificate(t.Context())
	require.NoError(t, err)

	assert.Equal(t, made, key)
	assert.Equal(t, made, cert.Leaf.RawSubjectPublicKeyInfo)
	assert.Equal(t, before, snapshotOf(t, dir))
}

func TestReadOnlyMakesNoKey(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "client")

	_, err := file.NewReadOnly(dir).Certificate(t.Context())

	require.ErrorIs(t, err, keystore.ErrNoKey)
	assert.NoDirExists(t, dir)
	require.NoError(t, os.Mkdir(dir, 0o700))
	_, err = file.NewReadOnly(dir).PublicKey(t.Context())
	require.ErrorIs(t, err, keystore.ErrNoKey)
	assert.Equal(t, map[string]string{dir: "drwx------ "}, snapshotOf(t, dir))
}

func TestReadOnlyMakesTheMissingCertificateInMemory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "client")
	made, err := file.New(dir).PublicKey(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dir, file.CertificateFile)))
	before := snapshotOf(t, dir)

	cert, err := file.NewReadOnly(dir).Certificate(t.Context())

	require.NoError(t, err)
	assert.Equal(t, made, cert.Leaf.RawSubjectPublicKeyInfo)
	assert.Equal(t, before, snapshotOf(t, dir))
}
