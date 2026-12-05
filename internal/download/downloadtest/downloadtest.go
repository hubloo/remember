// Package downloadtest is the contract suite of download.Downloads: every implementation fetches a
// pinned artifact once, over https alone, extracts the entry of a zip, and never keeps nor returns
// a file that differs from its pin.
package downloadtest

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash/crc32"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/download"
)

// New returns the Downloads under test, keeping its artifacts in folder and fetching them through
// client, which trusts the https server of the suite.
type New func(t *testing.T, folder download.Folder, client *http.Client) download.Downloads

// Run runs the contract suite against the Downloads newDownloads returns.
func Run(t *testing.T, newDownloads New) {
	t.Helper()
	t.Run("fetches an artifact once", func(t *testing.T) {
		s := newSource(t)
		content := []byte("the weights of a model")
		a := s.serve("model.bin", content)
		a.Path = "models/tiny/model.bin"
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
		path, err := d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(folder, "models", "tiny", "model.bin"), path)
		assert.Equal(t, content, read(t, path))

		again, err := d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, path, again)
		found, err := d.Find(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, path, found)
		assert.Equal(t, 1, s.requests("model.bin"))
	})

	t.Run("follows a redirect to https", func(t *testing.T) {
		s := newSource(t)
		content := []byte("the weights of a model")
		s.serve("cdn/model.bin", content)
		a := s.redirect("model.bin", s.url("cdn/model.bin"))
		a.Pin = PinOf(content)
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())

		path, err := d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, content, read(t, path))
	})

	t.Run("refuses a redirect off https", func(t *testing.T) {
		s := newSource(t)
		plain := newPlain(t, []byte("the weights of a model"))
		a := s.redirect("model.bin", plain.URL+"/model.bin")
		a.Pin = PinOf([]byte("the weights of a model"))
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrInsecureRedirect)
		assert.Equal(t, 1, s.requests("model.bin"))
		assert.Zero(t, plain.requests.Load(), "nothing is asked over http")
		assert.Empty(t, files(t, folder))
	})

	t.Run("fetches an artifact once for callers at the same time", func(t *testing.T) {
		s := newSource(t)
		a := s.serve("model.bin", bytes.Repeat([]byte("weights "), 4096))
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())

		paths := make([]string, 4)
		errs := make([]error, 4)
		var wg sync.WaitGroup
		for i := range paths {
			wg.Go(func() { paths[i], errs[i] = d.Fetch(t.Context(), a) })
		}
		wg.Wait()
		for i := range paths {
			require.NoError(t, errs[i])
			assert.Equal(t, paths[0], paths[i])
		}
		assert.Equal(t, 1, s.requests("model.bin"))
	})

	t.Run("refuses a file that differs from its pin", func(t *testing.T) {
		s := newSource(t)
		a := s.serve("model.bin", []byte("the weights of a model"))
		a.Pin = PinOf([]byte("the weights of a MODEL"))
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrChecksum)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
		assert.Empty(t, files(t, folder))
	})

	t.Run("refuses a file larger than its pin", func(t *testing.T) {
		s := newSource(t)
		a := s.serve("model.bin", []byte("the weights of a model, and more"))
		a.Pin = PinOf([]byte("the weights of a model"))
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.Error(t, err)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
	})

	t.Run("fails when the source fails", func(t *testing.T) {
		s := newSource(t)
		a := s.serve("model.bin", []byte("the weights of a model"))
		a.URL = s.url("missing.bin")
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.Error(t, err)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
	})

	t.Run("fetches again a file that changed in the folder", func(t *testing.T) {
		s := newSource(t)
		content := []byte("the weights of a model")
		a := s.serve("model.bin", content)
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())
		path, err := d.Fetch(t.Context(), a)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, []byte("the weights of a MODEL"), 0o600))

		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrChecksum)
		path, err = d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, content, read(t, path))
		assert.Equal(t, 2, s.requests("model.bin"))
	})

	t.Run("extracts the entry of a zip", func(t *testing.T) {
		s := newSource(t)
		lib := bytes.Repeat([]byte("a library "), 1000)
		archive := Zip(t, map[string][]byte{"runtimes/osx-arm64/native/lib.dylib": lib, "README.md": []byte("read me")})
		a := s.serve("package.zip", archive)
		a.Path = "runtime/1.0.0/lib.dylib"
		a.Zip = &download.Zip{Pin: a.Pin, Entry: "runtimes/osx-arm64/native/lib.dylib"}
		a.Pin = PinOf(lib)
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		path, err := d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(folder, "runtime", "1.0.0", "lib.dylib"), path)
		assert.Equal(t, lib, read(t, path))
		assert.Equal(t, []string{"runtime/1.0.0/lib.dylib"}, files(t, folder))
		_, err = d.Fetch(t.Context(), a)
		require.NoError(t, err)
		assert.Equal(t, 1, s.requests("package.zip"))
	})

	t.Run("refuses a zip without the entry", func(t *testing.T) {
		s := newSource(t)
		archive := Zip(t, map[string][]byte{"README.md": []byte("read me")})
		a := s.serve("package.zip", archive)
		a.Zip = &download.Zip{Pin: a.Pin, Entry: "lib.dylib"}
		a.Pin = PinOf([]byte("a library"))
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrNoEntry)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
	})

	t.Run("refuses an entry that differs from its pin", func(t *testing.T) {
		s := newSource(t)
		archive := Zip(t, map[string][]byte{"lib.dylib": []byte("a library")})
		a := s.serve("package.zip", archive)
		a.Zip = &download.Zip{Pin: a.Pin, Entry: "lib.dylib"}
		a.Pin = PinOf([]byte("a LIBRARY"))
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrChecksum)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
		assert.Empty(t, files(t, folder))
	})

	t.Run("refuses an entry of another size than its pin", func(t *testing.T) {
		s := newSource(t)
		archive := Zip(t, map[string][]byte{"lib.dylib": []byte("a library, longer")})
		a := s.serve("package.zip", archive)
		a.Zip = &download.Zip{Pin: a.Pin, Entry: "lib.dylib"}
		a.Pin = PinOf([]byte("a library"))
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrChecksum)
		assert.Empty(t, files(t, folder))
	})

	t.Run("refuses an entry that inflates past its declared size", func(t *testing.T) {
		s := newSource(t)
		lib := []byte("a library")
		archive := Inflating(t, "lib.dylib", int64(len(lib)), bytes.Repeat([]byte("a library "), 10000))
		a := s.serve("package.zip", archive)
		a.Zip = &download.Zip{Pin: a.Pin, Entry: "lib.dylib"}
		a.Pin = PinOf(lib)
		folder := t.TempDir()
		d := newDownloads(t, download.Folder(folder), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.Error(t, err)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
		assert.Empty(t, files(t, folder))
	})

	t.Run("refuses a zip that differs from its pin", func(t *testing.T) {
		s := newSource(t)
		archive := Zip(t, map[string][]byte{"lib.dylib": []byte("a library")})
		a := s.serve("package.zip", archive)
		a.Zip = &download.Zip{Pin: PinOf(Zip(t, map[string][]byte{"lib.dylib": []byte("a LIBRARY")})), Entry: "lib.dylib"}
		a.Pin = PinOf([]byte("a library"))
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())

		_, err := d.Fetch(t.Context(), a)
		require.ErrorIs(t, err, download.ErrChecksum)
	})

	t.Run("refuses an artifact it cannot fetch safely", func(t *testing.T) {
		s := newSource(t)
		valid := s.serve("model.bin", []byte("the weights of a model"))
		cases := map[string]func(a *download.Artifact){
			"no path":          func(a *download.Artifact) { a.Path = "" },
			"an absolute path": func(a *download.Artifact) { a.Path = "/etc/model.bin" },
			"a path outside":   func(a *download.Artifact) { a.Path = "../model.bin" },
			"a path not clean": func(a *download.Artifact) { a.Path = "models/../model.bin" },
			"a plain http url": func(a *download.Artifact) { a.URL = strings.Replace(a.URL, "https:", "http:", 1) },
			"no url":           func(a *download.Artifact) { a.URL = "" },
			"no size":          func(a *download.Artifact) { a.Pin.Size = 0 },
			"no checksum":      func(a *download.Artifact) { a.Pin.SHA256 = "" },
			"a checksum too short": func(a *download.Artifact) {
				a.Pin.SHA256 = a.Pin.SHA256[:10]
			},
			"a checksum in uppercase": func(a *download.Artifact) { a.Pin.SHA256 = strings.ToUpper(a.Pin.SHA256) },
			"a zip without entry":     func(a *download.Artifact) { a.Zip = &download.Zip{Pin: a.Pin} },
			"a zip without pin":       func(a *download.Artifact) { a.Zip = &download.Zip{Entry: "lib.dylib"} },
		}
		for name, change := range cases {
			t.Run(name, func(t *testing.T) {
				a := valid
				change(&a)
				d := newDownloads(t, download.Folder(t.TempDir()), s.client())
				_, err := d.Fetch(t.Context(), a)
				require.ErrorIs(t, err, download.ErrInvalidArtifact)
				_, err = d.Find(t.Context(), a)
				require.ErrorIs(t, err, download.ErrInvalidArtifact)
			})
		}
		assert.Equal(t, 0, s.requests("model.bin"))
	})

	t.Run("stops when its context ends", func(t *testing.T) {
		s := newSource(t)
		a := s.serve("model.bin", []byte("the weights of a model"))
		d := newDownloads(t, download.Folder(t.TempDir()), s.client())
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := d.Fetch(ctx, a)
		require.ErrorIs(t, err, context.Canceled)
		_, err = d.Find(t.Context(), a)
		require.ErrorIs(t, err, download.ErrAbsent)
	})
}

// PinOf returns the pin of content.
func PinOf(content []byte) download.Pin {
	sum := sha256.Sum256(content)
	return download.Pin{Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

// Zip returns a zip holding entries, each deflated.
func Zip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range entries {
		f, err := w.Create(name)
		require.NoError(t, err)
		_, err = f.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// Inflating returns a zip whose entry name declares size bytes once inflated, but inflates into
// content: a zip that lies about its entry.
func Inflating(t *testing.T, name string, size int64, content []byte) []byte {
	t.Helper()
	var deflated bytes.Buffer
	fw, err := flate.NewWriter(&deflated, flate.BestCompression)
	require.NoError(t, err)
	_, err = fw.Write(content)
	require.NoError(t, err)
	require.NoError(t, fw.Close())
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateRaw(&zip.FileHeader{
		Name: name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(content[:size]),
		CompressedSize64: uint64(deflated.Len()), UncompressedSize64: uint64(size), //nolint:gosec // sizes of the test
	})
	require.NoError(t, err)
	_, err = f.Write(deflated.Bytes())
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

// source is an https server of files, counting the requests of each.
type source struct {
	server *httptest.Server
	mu     sync.Mutex
	files  map[string][]byte
	// redirects sends a name to another address.
	redirects map[string]string
	count     map[string]int
}

func newSource(t *testing.T) *source {
	t.Helper()
	s := &source{files: map[string][]byte{}, redirects: map[string]string{}, count: map[string]int{}}
	s.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		s.mu.Lock()
		s.count[name]++
		content, ok := s.files[name]
		to, redirected := s.redirects[name]
		s.mu.Unlock()
		if redirected {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(s.server.Close)
	return s
}

// serve serves content under name and returns an artifact of it, kept under its name.
func (s *source) serve(name string, content []byte) download.Artifact {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[name] = content
	return download.Artifact{Path: name, URL: s.url(name), Pin: PinOf(content)}
}

// redirect answers name with a redirect to address, and returns an artifact of name, its pin
// left to the test.
func (s *source) redirect(name, address string) download.Artifact {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.redirects[name] = address
	return download.Artifact{Path: name, URL: s.url(name)}
}

func (s *source) url(name string) string { return s.server.URL + "/" + name }

// plain is a plain http server of one file, counting its requests.
type plain struct {
	URL      string
	requests atomic.Int64
}

func newPlain(t *testing.T, content []byte) *plain {
	t.Helper()
	p := &plain{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.requests.Add(1)
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(server.Close)
	p.URL = server.URL
	return p
}

func (s *source) client() *http.Client { return s.server.Client() }

func (s *source) requests(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count[name]
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // a file of the test
	require.NoError(t, err)
	return b
}

// files lists the files under folder, slash-separated and relative to it.
func files(t *testing.T, folder string) []string {
	t.Helper()
	var list []string
	err := filepath.WalkDir(folder, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(folder, path)
		list = append(list, filepath.ToSlash(rel))
		return err //nolint:wrapcheck // the walk of the test
	})
	require.NoError(t, err)
	return list
}
