package https_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/downloadtest"
	"github.com/hubloo/remember/internal/download/https"
)

func TestDownloads(t *testing.T) {
	downloadtest.Run(t, func(t *testing.T, folder download.Folder, client *http.Client) download.Downloads {
		return mustDownloads(t, folder, zerolog.Nop(), https.Options{Client: client})
	})
}

// mustDownloads returns the Downloads of folder, which the test made absolute.
func mustDownloads(t *testing.T, folder download.Folder, log zerolog.Logger, o https.Options) download.Downloads {
	t.Helper()
	d, err := https.NewDownloads(folder, log, o)
	require.NoError(t, err)
	return d
}

func TestRefusesARelativeFolder(t *testing.T) {
	for _, folder := range []download.Folder{"", "downloads", "./server/downloads"} {
		_, err := https.NewDownloads(folder, zerolog.Nop(), https.Options{})
		require.ErrorIs(t, err, download.ErrInvalidFolder, "%q", folder)
	}
}

func TestStopsAfterTenRedirects(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/weights.bin", http.StatusFound) })

	_, err := newDownloads(t, s, t.TempDir()).Fetch(t.Context(), s.artifact())
	require.ErrorContains(t, err, "stopped after 10 redirects")
	assert.Len(t, s.requests(), 10)
}

func TestKeepsTheRedirectPolicyOfItsClient(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) })
	client := s.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("no redirect at all") }

	_, err := mustDownloads(t, download.Folder(t.TempDir()), zerolog.Nop(), https.Options{Client: client}).Fetch(t.Context(), s.artifact())
	require.ErrorContains(t, err, "no redirect at all")
	assert.NotNil(t, client.CheckRedirect, "the client of the caller stays as it was")
}

func TestKeepsTheQueryOfARedirectOutOfItsErrors(t *testing.T) {
	s := newServer(t)
	unreachable := httptest.NewTLSServer(http.NotFoundHandler())
	unreachable.Close()
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, unreachable.URL+"/weights.bin?X-Signature=s3cr3t#part", http.StatusFound)
	})

	_, err := newDownloads(t, s, t.TempDir()).Fetch(t.Context(), s.artifact())
	require.Error(t, err)
	assert.Contains(t, err.Error(), unreachable.URL+"/weights.bin")
	assert.NotContains(t, err.Error(), "s3cr3t")
}

func TestModule(t *testing.T) {
	var d download.Downloads
	app := fxtest.New(t,
		fx.Supply(download.Folder(t.TempDir()), zerolog.Nop()),
		https.Module,
		fx.Populate(&d),
	)
	app.RequireStart().RequireStop()
	assert.NotNil(t, d)
}

// weights is the content the tests download: large enough to arrive in several reads.
var weights = bytes.Repeat([]byte("0123456789abcdef"), 4096)

// server is an https source of weights whose answers a test chooses.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	ranges []string
	// answer answers a request; nil serves weights with the ranges of net/http.
	answer func(w http.ResponseWriter, r *http.Request)
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.ranges = append(s.ranges, r.Header.Get("Range"))
		answer := s.answer
		s.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		http.ServeContent(w, r, "weights.bin", time.Time{}, bytes.NewReader(weights))
	}))
	t.Cleanup(s.Close)
	return s
}

// requests lists the Range header of each request, empty for none.
func (s *server) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ranges...)
}

func (s *server) setAnswer(answer func(w http.ResponseWriter, r *http.Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

func (s *server) artifact() download.Artifact {
	return download.Artifact{Path: "models/weights.bin", URL: s.URL + "/weights.bin", Pin: downloadtest.PinOf(weights)}
}

func newDownloads(t *testing.T, s *server, folder string) download.Downloads {
	t.Helper()
	return mustDownloads(t, download.Folder(folder), zerolog.Nop(), https.Options{Client: s.Client()})
}

// leave writes what a download of the weights that never finished left: their part.
func leave(t *testing.T, folder string, content []byte) {
	t.Helper()
	part := filepath.Join(folder, "models", "weights.bin.part")
	require.NoError(t, os.MkdirAll(filepath.Dir(part), 0o700))
	require.NoError(t, os.WriteFile(part, content, 0o600))
}

func fetchWeights(t *testing.T, d download.Downloads, a download.Artifact) {
	t.Helper()
	path, err := d.Fetch(t.Context(), a)
	require.NoError(t, err)
	got, err := os.ReadFile(path) //nolint:gosec // a file of the test
	require.NoError(t, err)
	assert.Equal(t, weights, got)
	assert.NoFileExists(t, path+".part")
}

func TestResumesWhatADownloadLeft(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	leave(t, folder, weights[:1000])

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{"bytes=1000-"}, s.requests())
}

func TestChecksAWholePartWithoutDownloading(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	leave(t, folder, weights)

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Empty(t, s.requests())
}

func TestRemovesWhatAnEarlierDownloadLeftNextToAWholeFile(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	place := filepath.Join(folder, "models", "weights.bin")
	require.NoError(t, os.MkdirAll(filepath.Dir(place), 0o700))
	require.NoError(t, os.WriteFile(place, weights, 0o600))
	for _, left := range []string{place + ".part", place + ".zip", place + ".zip.part"} {
		require.NoError(t, os.WriteFile(left, weights[:10], 0o600))
	}

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())

	assert.Empty(t, s.requests())
	assert.NoFileExists(t, place+".zip")
	assert.NoFileExists(t, place+".zip.part")
}

func TestLogsWhatAnEarlierDownloadLeftAndCannotBeRemoved(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	place := filepath.Join(folder, "models", "weights.bin")
	require.NoError(t, os.MkdirAll(place+".part", 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(place+".part", "inside"), nil, 0o600))
	require.NoError(t, os.WriteFile(place, weights, 0o600))
	var log bytes.Buffer
	d := mustDownloads(t, download.Folder(folder), zerolog.New(&log), https.Options{Client: s.Client()})

	_, err := d.Fetch(t.Context(), s.artifact())

	require.NoError(t, err)
	assert.Contains(t, log.String(), "remove what an earlier download left")
}

func TestRestartsWhenThePartIsLargerThanThePin(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	leave(t, folder, append(append([]byte(nil), weights...), "and more"...))

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{""}, s.requests())
}

func TestRestartsWhenTheResumedFileDiffers(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	leave(t, folder, bytes.Repeat([]byte("x"), 1000))

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{"bytes=1000-", ""}, s.requests())
}

func TestRestartsWhenTheSourceIgnoresTheRange(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(weights) })
	folder := t.TempDir()
	leave(t, folder, weights[:1000])

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{"bytes=1000-"}, s.requests())
}

func TestRestartsWhenTheSourceRefusesTheRange(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		_, _ = w.Write(weights)
	})
	folder := t.TempDir()
	leave(t, folder, weights[:1000])

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{"bytes=1000-", ""}, s.requests())
}

func TestRestartsWhenTheSourceAnswersAnotherRange(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 0-9/"+strconv.Itoa(len(weights)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(weights[:10])
			return
		}
		_, _ = w.Write(weights)
	})
	folder := t.TempDir()
	leave(t, folder, weights[:1000])

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
	assert.Equal(t, []string{"bytes=1000-", ""}, s.requests())
}

func TestKeepsWhatACutDownloadReceived(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		// A body shorter than its length: net/http closes the connection after it.
		w.Header().Set("Content-Length", strconv.Itoa(len(weights)))
		_, _ = w.Write(weights[:5000])
	})
	folder := t.TempDir()
	d := newDownloads(t, s, folder)
	a := s.artifact()

	_, err := d.Fetch(t.Context(), a)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cut after 5000 of")
	_, err = d.Find(t.Context(), a)
	require.ErrorIs(t, err, download.ErrAbsent)

	s.setAnswer(nil)
	fetchWeights(t, d, a)
	assert.Equal(t, []string{"", "bytes=5000-"}, s.requests())
}

func TestFailsAShortFile(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(weights[:5000]) })
	d := newDownloads(t, s, t.TempDir())

	_, err := d.Fetch(t.Context(), s.artifact())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cut after 5000 of")
}

func TestGivesUpAStalledDownload(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(weights)))
		_, _ = w.Write(weights[:5000])
		w.(http.Flusher).Flush() //nolint:forcetypeassert // the writer of net/http
		<-r.Context().Done()
	})
	folder := t.TempDir()
	d := mustDownloads(t, download.Folder(folder), zerolog.Nop(), https.Options{Client: s.Client(), Stall: 10 * time.Millisecond})

	_, err := d.Fetch(t.Context(), s.artifact())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no byte received for too long")
	assert.FileExists(t, filepath.Join(folder, "models", "weights.bin.part"))
}

func TestRefusesALengthLargerThanThePin(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(weights)+1))
		_, _ = w.Write(append(append([]byte(nil), weights...), 'x'))
	})
	folder := t.TempDir()

	_, err := newDownloads(t, s, folder).Fetch(t.Context(), s.artifact())
	require.ErrorIs(t, err, download.ErrTooLarge)
	assert.NoFileExists(t, filepath.Join(folder, "models", "weights.bin.part"))
}

func TestFailsOnAnErrorOfTheSource(t *testing.T) {
	s := newServer(t)
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })

	_, err := newDownloads(t, s, t.TempDir()).Fetch(t.Context(), s.artifact())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "500 Internal Server Error")
}

func TestFailsWhenTheSourceIsUnreachable(t *testing.T) {
	s := newServer(t)
	a := s.artifact()
	s.Close()

	_, err := newDownloads(t, s, t.TempDir()).Fetch(t.Context(), a)
	require.Error(t, err)
}

func TestReplacesAFolderInThePlaceOfAFile(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(folder, "models", "weights.bin"), 0o700))

	fetchWeights(t, newDownloads(t, s, folder), s.artifact())
}

func TestFailsWhenAFileThatDiffersCannotBeRemoved(t *testing.T) {
	s := newServer(t)
	folder := t.TempDir()
	models := filepath.Join(folder, "models")
	require.NoError(t, os.MkdirAll(models, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(models, "weights.bin"), []byte("other weights"), 0o600))
	require.NoError(t, os.Chmod(models, 0o500))       //nolint:gosec // a folder of the test, read-only on purpose
	t.Cleanup(func() { _ = os.Chmod(models, 0o700) }) //nolint:gosec // writable again for its removal

	_, err := newDownloads(t, s, folder).Fetch(t.Context(), s.artifact())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "remove models/weights.bin")
}

func TestFailsWhenTheFolderCannotBeMade(t *testing.T) {
	s := newServer(t)
	folder := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(folder, nil, 0o600))

	_, err := newDownloads(t, s, folder).Fetch(t.Context(), s.artifact())
	require.Error(t, err)
}

func TestExtractsTheZipADownloadLeft(t *testing.T) {
	s := newServer(t)
	archive := downloadtest.Zip(t, map[string][]byte{"lib.dylib": weights})
	folder := t.TempDir()
	zipPath := filepath.Join(folder, "runtime", "lib.dylib.zip")
	require.NoError(t, os.MkdirAll(filepath.Dir(zipPath), 0o700))
	require.NoError(t, os.WriteFile(zipPath, archive, 0o600))
	a := download.Artifact{
		Path: "runtime/lib.dylib", URL: s.URL + "/package.zip", Pin: downloadtest.PinOf(weights),
		Zip: &download.Zip{Pin: downloadtest.PinOf(archive), Entry: "lib.dylib"},
	}

	path, err := newDownloads(t, s, folder).Fetch(t.Context(), a)
	require.NoError(t, err)
	got, err := os.ReadFile(path) //nolint:gosec // a file of the test
	require.NoError(t, err)
	assert.Equal(t, weights, got)
	assert.NoFileExists(t, zipPath)
	assert.Empty(t, s.requests())
}

func TestReplacesAZipThatDiffers(t *testing.T) {
	s := newServer(t)
	archive := downloadtest.Zip(t, map[string][]byte{"lib.dylib": weights})
	s.setAnswer(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive) })
	folder := t.TempDir()
	zipPath := filepath.Join(folder, "runtime", "lib.dylib.zip")
	require.NoError(t, os.MkdirAll(filepath.Dir(zipPath), 0o700))
	require.NoError(t, os.WriteFile(zipPath, []byte("not a zip"), 0o600))
	a := download.Artifact{
		Path: "runtime/lib.dylib", URL: s.URL + "/package.zip", Pin: downloadtest.PinOf(weights),
		Zip: &download.Zip{Pin: downloadtest.PinOf(archive), Entry: "lib.dylib"},
	}

	_, err := newDownloads(t, s, folder).Fetch(t.Context(), a)
	require.NoError(t, err)
	assert.Equal(t, []string{""}, s.requests())
}

func TestLogsItsProgressNeverItsContent(t *testing.T) {
	s := newServer(t)
	var logs bytes.Buffer
	d := mustDownloads(t, download.Folder(t.TempDir()), zerolog.New(&logs), https.Options{Client: s.Client()})

	fetchWeights(t, d, s.artifact())
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.GreaterOrEqual(t, len(lines), 3)
	assert.Contains(t, lines[0], `"percent":0`)
	assert.Contains(t, lines[0], `"path":"models/weights.bin"`)
	assert.Contains(t, lines[len(lines)-1], `"message":"downloaded"`)
	assert.NotContains(t, logs.String(), "0123456789abcdef")
}

func TestStopsWhileWaitingForAnotherFetch(t *testing.T) {
	s := newServer(t)
	release := make(chan struct{})
	started := make(chan struct{})
	s.setAnswer(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		http.ServeContent(w, r, "weights.bin", time.Time{}, bytes.NewReader(weights))
	})
	d := newDownloads(t, s, t.TempDir())
	a := s.artifact()
	first := make(chan error, 1)
	go func() {
		_, err := d.Fetch(t.Context(), a)
		first <- err
	}()
	<-started

	// The second fetch waits for the first until its context ends.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := d.Fetch(ctx, a)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	close(release)
	require.NoError(t, <-first)
}

func TestFindStopsWhenItsContextEnds(t *testing.T) {
	s := newServer(t)
	d := newDownloads(t, s, t.TempDir())
	a := s.artifact()
	fetchWeights(t, d, a)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := d.Find(ctx, a)
	require.ErrorIs(t, err, context.Canceled)
}
