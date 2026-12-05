package files_test

import (
	"bytes"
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

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/capture/files"
	"github.com/hubloo/remember/pkg/kit/config"
)

const session = "0b7e2a52-9d1c-4f3e-8a6b-2c4d6e8f0a1b"

// queueIn returns the queue of the files of dir, of the default limit, which logs nothing.
func queueIn(dir string) capture.Queue {
	return files.New(dir, 0, zerolog.Nop())
}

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
	q := queueIn(queueDir(t))

	appendAll(t, q, session, "first", "a record\nof two lines", "", "\x00\xff binary")

	assert.Equal(t, []string{"first", "a record\nof two lines", "", "\x00\xff binary"}, pending(t, q, session))
}

func TestAppendKeepsTheSessionsApart(t *testing.T) {
	q := queueIn(queueDir(t))

	appendAll(t, q, session, "of the first")
	appendAll(t, q, "other", "of the other")

	assert.Equal(t, []string{"of the first"}, pending(t, q, session))
	assert.Equal(t, []string{"of the other"}, pending(t, q, "other"))
}

func TestPendingIsEmptyWithoutAQueue(t *testing.T) {
	dir := queueDir(t)

	assert.Empty(t, pending(t, queueIn(dir), session))
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestAppendMakesTheFolderAndTheFilesForTheirOwnerAlone(t *testing.T) {
	dir := queueDir(t)

	appendAll(t, queueIn(dir), session, "record")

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

	appendAll(t, queueIn(dir), session, "record")

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
}

func TestAnotherQueueReadsTheRecords(t *testing.T) {
	dir := queueDir(t)
	appendAll(t, queueIn(dir), session, "first")
	appendAll(t, queueIn(dir), session, "second")

	assert.Equal(t, []string{"first", "second"}, pending(t, queueIn(dir), session))
}

func TestQueuesRefuseAnInvalidSession(t *testing.T) {
	q := queueIn(queueDir(t))

	require.ErrorIs(t, q.Append(t.Context(), "../outside", []byte("record")), capture.ErrInvalidSession)
	_, err := q.Pending(t.Context(), "")
	require.ErrorIs(t, err, capture.ErrInvalidSession)
}

func TestQueuesStopWithTheirContext(t *testing.T) {
	q := queueIn(queueDir(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, q.Append(ctx, session, []byte("record")), context.Canceled)
	_, err := q.Pending(ctx, session)
	require.ErrorIs(t, err, context.Canceled)
}

func TestAppendFailsWhenTheFolderCannotBeMade(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(parent, nil, 0o600))

	err := queueIn(filepath.Join(parent, "queue")).Append(t.Context(), session, []byte("record"))

	require.ErrorContains(t, err, "make the folder of the queues")
}

func TestPendingFailsWhenTheLockCannotBeMade(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := queueIn(dir).Pending(t.Context(), session)

	require.ErrorContains(t, err, "open the lock of the queues")
}

func TestAppendFailsWhenTheQueueIsNoFile(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, session+".queue"), 0o700))
	q := queueIn(dir)

	require.ErrorContains(t, q.Append(t.Context(), session, []byte("record")), "open the queue")
	_, err := q.Pending(t.Context(), session)
	require.ErrorContains(t, err, "read the queue")
}

func TestPendingReadsAFileWithoutAHeaderAsEmpty(t *testing.T) {
	for _, content := range []string{"", "no header", "remember-queue 1 gen\n", "remember-queue 1 gen -1\n", "remember-queue 2 gen 0\n"} {
		dir := queueDir(t)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".queue"), []byte(content), 0o600))

		assert.Empty(t, pending(t, queueIn(dir), session), content)
	}
}

func TestPendingSkipsALineThatDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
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
			q := queueIn(dir)
			for i := range each {
				errs[w*each+i] = q.Append(t.Context(), session, fmt.Appendf(nil, "%d-%d", w, i))
			}
		})
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	assertEveryRecordOnceInOrder(t, pending(t, queueIn(dir), session), writers, each)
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
	assertEveryRecordOnceInOrder(t, pending(t, queueIn(dir), session), processes, each)
}

// TestHelperProcessAppends is the process TestAppendsOfProcessesKeepEveryRecord starts: it appends
// its records to the queue of the folder it is given.
func TestHelperProcessAppends(t *testing.T) {
	h, err := config.Load[helper]()
	require.NoError(t, err)
	if h.Dir == "" {
		t.Skip("a helper of TestAppendsOfProcessesKeepEveryRecord")
	}
	q := queueIn(h.Dir)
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
	q := queueIn(dir)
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
	go func() { done <- queueIn(dir).Append(t.Context(), session, []byte("record")) }()

	release()

	require.NoError(t, <-done)
	assert.Equal(t, []string{"record"}, pending(t, queueIn(dir), session))
}

// batch returns the records of the queue of session not confirmed yet, for confirm.
func batch(t *testing.T, q capture.Queue, session string) capture.Batch {
	t.Helper()
	b, err := q.Pending(t.Context(), session)
	require.NoError(t, err)
	return b
}

// confirm confirms the first n records of b.
func confirm(t *testing.T, q capture.Queue, b capture.Batch, n int) {
	t.Helper()
	require.NoError(t, q.Confirm(t.Context(), b, n))
}

func TestConfirmDropsTheFirstRecords(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, session, "first", "second", "third")

	confirm(t, q, batch(t, q, session), 2)

	assert.Equal(t, []string{"third"}, pending(t, q, session))
}

func TestConfirmRemovesAQueueConfirmedWhole(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first", "second")

	confirm(t, q, batch(t, q, session), 2)

	_, err := os.Stat(filepath.Join(dir, session+".queue"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Empty(t, pending(t, q, session))
}

func TestConfirmKeepsTheRecordsAppendedSinceTheBatch(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, session, "first", "second")
	b := batch(t, q, session)
	appendAll(t, q, session, "third")

	confirm(t, q, b, 2)

	assert.Equal(t, []string{"third"}, pending(t, q, session))
}

func TestConfirmingTwiceDropsOnce(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, session, "first", "second", "third")
	b := batch(t, q, session)

	confirm(t, q, b, 1)
	confirm(t, q, b, 1)

	assert.Equal(t, []string{"second", "third"}, pending(t, q, session))
}

func TestConfirmDropsNothingAnotherProcessConfirmedFirst(t *testing.T) {
	dir := queueDir(t)
	first, second := queueIn(dir), queueIn(dir)
	appendAll(t, first, session, "a", "b", "c")
	ofFirst, ofSecond := batch(t, first, session), batch(t, second, session)

	confirm(t, second, ofSecond, 2)
	appendAll(t, second, session, "d")
	confirm(t, first, ofFirst, 2)

	assert.Equal(t, []string{"c", "d"}, pending(t, first, session))
}

func TestConfirmDropsNothingOfAQueueMadeAgain(t *testing.T) {
	dir := queueDir(t)
	first, second := queueIn(dir), queueIn(dir)
	appendAll(t, first, session, "a", "b")
	ofFirst, ofSecond := batch(t, first, session), batch(t, second, session)
	confirm(t, second, ofSecond, 2)
	appendAll(t, second, session, "c", "d")

	confirm(t, first, ofFirst, 2)

	assert.Equal(t, []string{"c", "d"}, pending(t, first, session))
}

func TestConfirmTakesABatchAnotherQueueRead(t *testing.T) {
	dir := queueDir(t)
	appendAll(t, queueIn(dir), session, "first", "second")

	confirm(t, queueIn(dir), batch(t, queueIn(dir), session), 1)

	assert.Equal(t, []string{"second"}, pending(t, queueIn(dir), session))
}

func TestConfirmRefusesMoreThanTheBatchHolds(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, session, "first", "second")
	b := batch(t, q, session)

	require.ErrorIs(t, q.Confirm(t.Context(), b, 3), capture.ErrNotPending)
	require.ErrorIs(t, q.Confirm(t.Context(), b, -1), capture.ErrNotPending)
	require.ErrorIs(t, q.Confirm(t.Context(), capture.Batch{Session: session}, 1), capture.ErrNotPending)
	require.ErrorIs(t, q.Confirm(t.Context(), capture.Batch{Session: session, Records: b.Records}, 1), capture.ErrNotPending)
	confirm(t, q, b, 0)

	assert.Equal(t, []string{"first", "second"}, pending(t, q, session))
}

func TestConfirmRefusesAnInvalidSessionAndStopsWithItsContext(t *testing.T) {
	q := queueIn(queueDir(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, q.Confirm(t.Context(), capture.Batch{Session: "a/b"}, 0), capture.ErrInvalidSession)
	require.ErrorIs(t, q.Confirm(ctx, capture.Batch{Session: session}, 0), context.Canceled)
}

func TestConfirmDropsNothingOfAFolderRemoved(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first")
	b := batch(t, q, session)
	require.NoError(t, os.RemoveAll(dir))

	confirm(t, q, b, 1)

	_, err := os.Stat(dir)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestConfirmFailsWhenTheFolderIsReadOnly(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first", "second")
	b := batch(t, q, session)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	require.ErrorContains(t, q.Confirm(t.Context(), b, 1), "write a queue")
	require.ErrorContains(t, q.Confirm(t.Context(), b, 2), "remove the queue")
	require.NoError(t, os.Chmod(dir, 0o700))
	assert.Equal(t, []string{"first", "second"}, pending(t, q, session))
}

func TestConfirmFailsWhenTheQueueIsNoFile(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first")
	b := batch(t, q, session)
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0o700))

	require.ErrorContains(t, q.Confirm(t.Context(), b, 1), "read the queue")
}

func TestConfirmWaitsForTheLockAsLongAsItsContextLets(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "record")
	b := batch(t, q, session)
	holdLock(t, dir)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, q.Confirm(ctx, b, 1), context.DeadlineExceeded)
}

func sessions(t *testing.T, q capture.Queue) []string {
	t.Helper()
	sessions, err := q.Sessions(t.Context())
	require.NoError(t, err)
	return sessions
}

func TestSessionsListsTheQueuesWithPendingRecords(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, "b", "record")
	appendAll(t, q, "a.1", "record")
	appendAll(t, q, "a", "record")
	appendAll(t, q, session, "record")
	confirm(t, q, batch(t, q, session), 1)

	assert.Equal(t, []string{"a", "a.1", "b"}, sessions(t, q))
}

func TestSessionsIsEmptyWithoutAFolder(t *testing.T) {
	dir := queueDir(t)

	assert.Empty(t, sessions(t, queueIn(dir)))
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestSessionsClearsWhatACrashLeft(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "record")
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	write(".tmp-123", "remember-queue 1 gen 0\n")
	write("torn.queue", "remember-queue 1 gen 0\n0123")
	write("garbled.queue", "remember-queue 1 gen 0\n0123 abc\n")
	write("headless.queue", "remember-")
	write("notes.txt", "kept")
	write(".hidden.queue", "kept")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "folder.queue"), 0o700))

	assert.Equal(t, []string{session}, sessions(t, q))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	assert.ElementsMatch(t, []string{".lock", ".hidden.queue", "folder.queue", "notes.txt", session + ".queue"}, names)
}

func TestSessionsListsAQueueWhoseFirstLinesDoNotRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "record")
	path := filepath.Join(dir, session+".queue")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	head, rest, _ := strings.Cut(string(data), "\n")
	require.NoError(t, os.WriteFile(path, []byte(head+"\nnot a record\n"+rest), 0o600))

	assert.Equal(t, []string{session}, sessions(t, q))
}

func TestSessionsFailsWhenTheFolderCannotBeListed(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "record")
	require.NoError(t, os.Chmod(dir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := q.Sessions(t.Context())

	require.ErrorContains(t, err, "list the queues")
}

func TestSessionsFailsWhenAQueueCannotBeRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "record")
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.Chmod(path, 0o200))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	_, err := q.Sessions(t.Context())

	require.ErrorContains(t, err, "read the queue of "+session)
}

func TestSessionsStopsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := queueIn(queueDir(t)).Sessions(ctx)

	require.ErrorIs(t, err, context.Canceled)
}

// tear appends to the file of the queue of session in dir the part of a line a crash tore.
func tear(t *testing.T, dir, part string) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(dir, session+".queue"), os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = file.WriteString(part)
	require.NoError(t, err)
	require.NoError(t, file.Close())
}

// lineCount returns the count of the lines of the file of the queue of session in dir.
func lineCount(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, session+".queue"))
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(data), "\n"))
	return strings.Count(string(data), "\n")
}

func TestATornLastLineIsDroppedRatherThanGluedToTheNext(t *testing.T) {
	for _, part := range []string{"0badc0de dG9ybg", "0badc0de " + strings.Repeat("a", 10<<10)} {
		dir := queueDir(t)
		q := queueIn(dir)
		appendAll(t, q, session, "first", "second")
		tear(t, dir, part)

		assert.Equal(t, []string{"first", "second"}, pending(t, q, session))
		appendAll(t, q, session, "third")

		assert.Equal(t, []string{"first", "second", "third"}, pending(t, q, session))
		assert.Equal(t, 4, lineCount(t, dir))
	}
}

func TestConfirmDropsATornLastLine(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first", "second")
	tear(t, dir, "0badc0de")

	confirm(t, q, batch(t, q, session), 1)

	assert.Equal(t, 2, lineCount(t, dir))
	assert.Equal(t, []string{"second"}, pending(t, q, session))
}

// damageHeader replaces the header of the file of the queue of session in dir with head, the
// header lost whole when head is empty.
func damageHeader(t *testing.T, dir, head string) {
	t.Helper()
	path := filepath.Join(dir, session+".queue")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	_, rest, _ := strings.Cut(string(data), "\n")
	require.NoError(t, os.WriteFile(path, []byte(head+rest), 0o600))
}

func TestAppendKeepsTheRecordsOfAFileWhoseHeaderDoesNotRead(t *testing.T) {
	for _, head := range []string{"garbage\n", "remember-queue 2 gen 0\n", ""} {
		dir := queueDir(t)
		q := queueIn(dir)
		appendAll(t, q, session, "first", "second")
		damageHeader(t, dir, head)

		appendAll(t, q, session, "third")

		assert.Equal(t, []string{"first", "second", "third"}, pending(t, q, session), head)
		assert.Equal(t, 4, lineCount(t, dir), head)
	}
}

func TestAppendStartsAgainAFileWithoutHeaderNorRecord(t *testing.T) {
	for _, content := range []string{"", "remember-que", strings.Repeat("x", 200), "garbage\n0badc0de dG9ybg==\n"} {
		dir := queueDir(t)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".queue"), []byte(content), 0o600))
		q := queueIn(dir)

		appendAll(t, q, session, "record")

		assert.Equal(t, []string{"record"}, pending(t, q, session), content)
	}
}

func TestPendingKeepsTheRecordsOfAFileWhoseHeaderDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first", "second")
	damageHeader(t, dir, "garbage\n")

	assert.Equal(t, []string{session}, sessions(t, q))
	confirm(t, q, batch(t, q, session), 1)

	assert.Equal(t, []string{"second"}, pending(t, q, session))
	assert.Equal(t, 2, lineCount(t, dir))
}

func TestPendingRemovesAFileWithoutHeaderNorRecord(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first")
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.WriteFile(path, []byte("garbage\nnot a record\n"), 0o600))

	assert.Empty(t, pending(t, q, session))

	_, err := os.Stat(path)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestConfirmDropsNothingOfAFileWhoseHeaderNoLongerReads(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, session, "first", "second")
	b := batch(t, q, session)
	damageHeader(t, dir, "garbage\n")

	confirm(t, q, b, 1)

	assert.Equal(t, []string{"first", "second"}, pending(t, q, session))
}

// record returns the ith record of a test of the limit, a hundred bytes long.
func record(i int) string {
	return fmt.Sprintf("record %03d ", i) + strings.Repeat("x", 89)
}

// limited returns a queue of dir whose files do not exceed limit bytes, and what it logs.
func limited(dir string, limit int64) (capture.Queue, *bytes.Buffer) {
	var log bytes.Buffer
	return files.New(dir, limit, zerolog.New(&log)), &log
}

func TestAppendDropsTheOldestRecordsPastTheLimit(t *testing.T) {
	dir := queueDir(t)
	q, log := limited(dir, 2<<10)
	for i := range 30 {
		appendAll(t, q, session, record(i))
	}

	records := pending(t, q, session)
	require.NotEmpty(t, records)
	assert.Equal(t, record(29), records[len(records)-1])
	for i, r := range records[1:] {
		assert.Greater(t, r, records[i])
	}
	assert.Less(t, len(records), 30)
	info, err := os.Stat(filepath.Join(dir, session+".queue"))
	require.NoError(t, err)
	assert.LessOrEqual(t, info.Size(), int64(2<<10))
	assert.Contains(t, log.String(), `"session":"`+session+`"`)
	assert.Contains(t, log.String(), `"records":`)
	assert.NotContains(t, log.String(), "record 0")
}

func TestAppendPastTheLimitDropsDownToThreeQuartersOfIt(t *testing.T) {
	dir := queueDir(t)
	q, log := limited(dir, 2<<10)
	appendAll(t, q, session, record(0))
	for i := 1; log.Len() == 0; i++ {
		appendAll(t, q, session, record(i))
	}

	info, err := os.Stat(filepath.Join(dir, session+".queue"))
	require.NoError(t, err)
	assert.LessOrEqual(t, info.Size(), int64(3<<10)/2)
	assert.Greater(t, info.Size(), int64(1<<10))
}

func TestConfirmTakesABatchReadBeforeTheLimitDroppedRecords(t *testing.T) {
	q, _ := limited(queueDir(t), 1<<10)
	appendAll(t, q, session, record(0), record(1), record(2), record(3), record(4))
	b := batch(t, q, session)
	require.Len(t, b.Records, 5)
	appendAll(t, q, session, record(5), record(6))
	require.NotContains(t, pending(t, q, session), record(0))

	confirm(t, q, b, 1)
	confirm(t, q, b, 5)

	assert.Equal(t, []string{record(5), record(6)}, pending(t, q, session))
}

func TestAppendDropsAloneARecordLargerThanTheLimit(t *testing.T) {
	q, log := limited(queueDir(t), 1<<10)
	appendAll(t, q, session, "first")

	appendAll(t, q, session, strings.Repeat("content ", 200))

	assert.Equal(t, []string{"first"}, pending(t, q, session))
	assert.Contains(t, log.String(), `"session":"`+session+`"`)
	assert.Contains(t, log.String(), `"records":1`)
	assert.NotContains(t, log.String(), "content")
}

func TestAppendKeepsALargeRecordUnderTheDefaultLimit(t *testing.T) {
	q, log := limited(queueDir(t), 0)

	appendAll(t, q, session, strings.Repeat("x", 1<<20))

	assert.Len(t, pending(t, q, session), 1)
	assert.Empty(t, log.String())
}

func TestAppendKeepsTheLimitOfAFileWhoseHeaderDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q, _ := limited(dir, 2<<10)
	for i := range 13 {
		appendAll(t, q, session, record(i))
	}
	damageHeader(t, dir, "garbage\n")

	appendAll(t, q, session, record(13))

	records := pending(t, q, session)
	assert.Equal(t, record(13), records[len(records)-1])
	assert.NotContains(t, records, record(0))
}
