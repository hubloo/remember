package files_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/pkg/kit/config"
)

const session = "0b7e2a52-9d1c-4f3e-8a6b-2c4d6e8f0a1b"

func queueDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "client", "queue")
}

func appendAll(t *testing.T, q capture.Queue, session string, records ...string) {
	t.Helper()
	for _, r := range records {
		require.NoError(t, q.Append(t.Context(), session, []byte(r)))
	}
}

func pending(t *testing.T, q capture.Queue, session string) []string {
	t.Helper()
	batch, err := q.Pending(t.Context(), session)
	require.NoError(t, err)
	texts := make([]string, len(batch.Records))
	for i, r := range batch.Records {
		texts[i] = string(r)
	}
	return texts
}

func TestAppendKeepsTheRecordsInOrder(t *testing.T) {
	q := files.New(queueDir(t))

	appendAll(t, q, session, "first", "a record\nof two lines", "", "\x00\xff binary")

	assert.Equal(t, []string{"first", "a record\nof two lines", "", "\x00\xff binary"}, pending(t, q, session))
}

func TestAppendKeepsTheSessionsApart(t *testing.T) {
	q := files.New(queueDir(t))

	appendAll(t, q, session, "of the first")
	appendAll(t, q, "other", "of the other")

	assert.Equal(t, []string{"of the first"}, pending(t, q, session))
	assert.Equal(t, []string{"of the other"}, pending(t, q, "other"))
}

func TestPendingIsEmptyWithoutAQueue(t *testing.T) {
	dir := queueDir(t)

	assert.Empty(t, pending(t, files.New(dir), session))
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestAppendMakesTheFolderAndTheFilesForTheirOwnerAlone(t *testing.T) {
	dir := queueDir(t)

	appendAll(t, files.New(dir), session, "record")

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
		info, err := e.Info()
		require.NoError(t, err)
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), e.Name())
	}
	assert.ElementsMatch(t, []string{".lock", session + ".queue"}, names)
}

func TestAppendKeepsAFolderMadeBeforeToItsOwner(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o755))

	appendAll(t, files.New(dir), session, "record")

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
}

func TestAnotherQueueReadsTheRecords(t *testing.T) {
	dir := queueDir(t)
	appendAll(t, files.New(dir), session, "first")
	appendAll(t, files.New(dir), session, "second")

	assert.Equal(t, []string{"first", "second"}, pending(t, files.New(dir), session))
}

func TestQueuesRefuseAnInvalidSession(t *testing.T) {
	q := files.New(queueDir(t))

	require.ErrorIs(t, q.Append(t.Context(), "../outside", []byte("record")), capture.ErrInvalidSession)
	_, err := q.Pending(t.Context(), "")
	require.ErrorIs(t, err, capture.ErrInvalidSession)
}

func TestQueuesStopWithTheirContext(t *testing.T) {
	q := files.New(queueDir(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, q.Append(ctx, session, []byte("record")), context.Canceled)
	_, err := q.Pending(ctx, session)
	require.ErrorIs(t, err, context.Canceled)
}

func TestAppendFailsWhenTheFolderCannotBeMade(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(parent, nil, 0o600))

	err := files.New(filepath.Join(parent, "queue")).Append(t.Context(), session, []byte("record"))

	require.ErrorContains(t, err, "make the folder of the queues")
}

func TestPendingFailsWhenTheLockCannotBeMade(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := files.New(dir).Pending(t.Context(), session)

	require.ErrorContains(t, err, "open the lock of the queues")
}

func TestAppendFailsWhenTheQueueIsNoFile(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, session+".queue"), 0o700))
	q := files.New(dir)

	require.ErrorContains(t, q.Append(t.Context(), session, []byte("record")), "open the queue")
	_, err := q.Pending(t.Context(), session)
	require.ErrorContains(t, err, "read the queue")
}

func TestPendingReadsAFileWithoutAHeaderAsEmpty(t *testing.T) {
	for _, content := range []string{"", "no header", "remember-queue 1 gen\n", "remember-queue 1 gen -1\n", "remember-queue 2 gen 0\n"} {
		dir := queueDir(t)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".queue"), []byte(content), 0o600))

		assert.Empty(t, pending(t, files.New(dir), session), content)
	}
}

func TestPendingSkipsALineThatDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q := files.New(dir)
	appendAll(t, q, session, "first", "second", "third")
	path := filepath.Join(dir, session+".queue")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(data), "\n")
	lines[2] = "00000000 " + lines[2][9:]
	lines[3] = "not a line"
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600))

	assert.Equal(t, []string{"first"}, pending(t, q, session))
}

func TestAppendsOfGoroutinesKeepEveryRecord(t *testing.T) {
	dir := queueDir(t)
	const writers, each = 8, 5
	var wg sync.WaitGroup
	errs := make([]error, writers*each)
	for w := range writers {
		wg.Go(func() {
			q := files.New(dir)
			for i := range each {
				errs[w*each+i] = q.Append(t.Context(), session, fmt.Appendf(nil, "%d-%d", w, i))
			}
		})
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	assertEveryRecordOnceInOrder(t, pending(t, files.New(dir), session), writers, each)
}

// helperEnv names the folder a helper process appends to; the helper skips without it.
const helperEnv = "REMEMBER_TEST_QUEUE_HELPER"

// helper is what a helper process reads of its environment.
type helper struct {
	Dir  string `env:"REMEMBER_TEST_QUEUE_HELPER"`
	ID   string `env:"REMEMBER_TEST_QUEUE_HELPER_ID"`
	Each int    `env:"REMEMBER_TEST_QUEUE_HELPER_EACH"`
}

func TestAppendsOfProcessesKeepEveryRecord(t *testing.T) {
	dir := queueDir(t)
	const processes, each = 4, 5
	var wg sync.WaitGroup
	outputs := make([][]byte, processes)
	errs := make([]error, processes)
	for p := range processes {
		wg.Go(func() {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperProcessAppends$") //nolint:gosec // the test binary itself
			cmd.Env = append(config.Environ(), helperEnv+"="+dir, helperEnv+"_ID="+strconv.Itoa(p), helperEnv+"_EACH="+strconv.Itoa(each))
			outputs[p], errs[p] = cmd.CombinedOutput()
		})
	}
	wg.Wait()

	for p, err := range errs {
		require.NoError(t, err, string(outputs[p]))
	}
	assertEveryRecordOnceInOrder(t, pending(t, files.New(dir), session), processes, each)
}

// TestHelperProcessAppends is the process TestAppendsOfProcessesKeepEveryRecord starts: it appends
// its records to the queue of the folder it is given.
func TestHelperProcessAppends(t *testing.T) {
	h, err := config.Load[helper]()
	require.NoError(t, err)
	if h.Dir == "" {
		t.Skip("a helper of TestAppendsOfProcessesKeepEveryRecord")
	}
	q := files.New(h.Dir)
	for i := range h.Each {
		require.NoError(t, q.Append(t.Context(), session, []byte(h.ID+"-"+strconv.Itoa(i))))
	}
}

// assertEveryRecordOnceInOrder checks that records holds the records "w-i" of every writer w, each
// once, those of a writer in the order it appended them.
func assertEveryRecordOnceInOrder(t *testing.T, records []string, writers, each int) {
	t.Helper()
	require.Len(t, records, writers*each)
	next := make([]int, writers)
	for _, r := range records {
		var w, i int
		_, err := fmt.Sscanf(r, "%d-%d", &w, &i)
		require.NoError(t, err, r)
		assert.Equal(t, next[w], i, r)
		next[w]++
	}
}

// holdLock takes the lock of the folder of the queues as another process would, until the function
// it returns is called or the test ends.
func holdLock(t *testing.T, dir string) func() {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	file, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	require.NoError(t, err)
	require.NoError(t, syscall.Flock(int(file.Fd()), syscall.LOCK_EX))
	var once sync.Once
	release := func() {
		once.Do(func() {
			_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
			_ = file.Close()
		})
	}
	t.Cleanup(release)
	return release
}

func TestQueuesWaitForTheLockAsLongAsTheirContextLets(t *testing.T) {
	dir := queueDir(t)
	q := files.New(dir)
	appendAll(t, q, session, "record")
	holdLock(t, dir)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, q.Append(ctx, session, []byte("record")), context.DeadlineExceeded)
	_, err := q.Pending(ctx, session)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestAppendTakesTheLockOnceItsHolderReleasesIt(t *testing.T) {
	dir := queueDir(t)
	release := holdLock(t, dir)
	done := make(chan error, 1)
	go func() { done <- files.New(dir).Append(t.Context(), session, []byte("record")) }()

	release()

	require.NoError(t, <-done)
	assert.Equal(t, []string{"record"}, pending(t, files.New(dir), session))
}
