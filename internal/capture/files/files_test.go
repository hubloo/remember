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
	"github.com/hubloo/remember/internal/capture/capturetest"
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

// appendAll appends records to the queue of session.
func appendAll(t *testing.T, q capture.Queue, records ...string) {
	t.Helper()
	for _, r := range records {
		require.NoError(t, q.Append(t.Context(), session, []byte(r)))
	}
}

// pending returns the records of the queue of session not confirmed yet.
func pending(t *testing.T, q capture.Queue) []string {
	t.Helper()
	batch, err := q.Pending(t.Context(), session)
	require.NoError(t, err)
	texts := make([]string, len(batch.Records))
	for i, r := range batch.Records {
		texts[i] = string(r)
	}
	return texts
}

func TestPendingIsEmptyWithoutAQueue(t *testing.T) {
	dir := queueDir(t)

	assert.Empty(t, pending(t, queueIn(dir)))
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestAppendMakesTheFolderAndTheFilesForTheirOwnerAlone(t *testing.T) {
	dir := queueDir(t)

	appendAll(t, queueIn(dir), "record")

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

	appendAll(t, queueIn(dir), "record")

	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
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

		assert.Empty(t, pending(t, queueIn(dir)), content)
	}
}

func TestPendingSkipsALineThatDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second", "third")
	path := filepath.Join(dir, session+".queue")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(data), "\n")
	lines[2] = "00000000 " + lines[2][9:]
	lines[3] = "not a line"
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600))

	assert.Equal(t, []string{"first"}, pending(t, q))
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
	capturetest.EveryRecordOnceInOrder(t, pending(t, queueIn(dir)), processes, each)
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
	appendAll(t, q, "record")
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
	assert.Equal(t, []string{"record"}, pending(t, queueIn(dir)))
}

// batch returns the records of the queue of session not confirmed yet, for confirm.
func batch(t *testing.T, q capture.Queue) capture.Batch {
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

func TestConfirmRemovesAQueueConfirmedWhole(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second")

	confirm(t, q, batch(t, q), 2)

	_, err := os.Stat(filepath.Join(dir, session+".queue"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Empty(t, pending(t, q))
}

func TestConfirmDropsNothingOfAFolderRemoved(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first")
	b := batch(t, q)
	require.NoError(t, os.RemoveAll(dir))

	confirm(t, q, b, 1)

	_, err := os.Stat(dir)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestConfirmFailsWhenTheFolderIsReadOnly(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second")
	b := batch(t, q)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	require.ErrorContains(t, q.Confirm(t.Context(), b, 1), "write a queue")
	require.ErrorContains(t, q.Confirm(t.Context(), b, 2), "remove the queue")
	require.NoError(t, os.Chmod(dir, 0o700))
	assert.Equal(t, []string{"first", "second"}, pending(t, q))
}

func TestConfirmFailsWhenTheQueueIsNoFile(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first")
	b := batch(t, q)
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0o700))

	require.ErrorContains(t, q.Confirm(t.Context(), b, 1), "read the queue")
}

func TestConfirmWaitsForTheLockAsLongAsItsContextLets(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "record")
	b := batch(t, q)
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

func TestSessionsIsEmptyWithoutAFolder(t *testing.T) {
	dir := queueDir(t)

	assert.Empty(t, sessions(t, queueIn(dir)))
	_, err := os.Stat(dir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestSessionsClearsWhatACrashLeft(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "record")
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
	appendAll(t, q, "record")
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
	appendAll(t, q, "record")
	require.NoError(t, os.Chmod(dir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	_, err := q.Sessions(t.Context())

	require.ErrorContains(t, err, "list the queues")
}

func TestSessionsFailsWhenAQueueCannotBeRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "record")
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.Chmod(path, 0o200))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	_, err := q.Sessions(t.Context())

	require.ErrorContains(t, err, "read the queue of "+session)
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
		appendAll(t, q, "first", "second")
		tear(t, dir, part)

		assert.Equal(t, []string{"first", "second"}, pending(t, q))
		appendAll(t, q, "third")

		assert.Equal(t, []string{"first", "second", "third"}, pending(t, q))
		assert.Equal(t, 4, lineCount(t, dir))
	}
}

func TestConfirmDropsATornLastLine(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second")
	tear(t, dir, "0badc0de")

	confirm(t, q, batch(t, q), 1)

	assert.Equal(t, 2, lineCount(t, dir))
	assert.Equal(t, []string{"second"}, pending(t, q))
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
		appendAll(t, q, "first", "second")
		damageHeader(t, dir, head)

		appendAll(t, q, "third")

		assert.Equal(t, []string{"first", "second", "third"}, pending(t, q), head)
		assert.Equal(t, 4, lineCount(t, dir), head)
	}
}

func TestAppendStartsAgainAFileWithoutHeaderNorRecord(t *testing.T) {
	for _, content := range []string{"", "remember-que", strings.Repeat("x", 200), "garbage\n0badc0de dG9ybg==\n"} {
		dir := queueDir(t)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".queue"), []byte(content), 0o600))
		q := queueIn(dir)

		appendAll(t, q, "record")

		assert.Equal(t, []string{"record"}, pending(t, q), content)
	}
}

func TestPendingKeepsTheRecordsOfAFileWhoseHeaderDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second")
	damageHeader(t, dir, "garbage\n")

	assert.Equal(t, []string{session}, sessions(t, q))
	confirm(t, q, batch(t, q), 1)

	assert.Equal(t, []string{"second"}, pending(t, q))
	assert.Equal(t, 2, lineCount(t, dir))
}

func TestPendingRemovesAFileWithoutHeaderNorRecord(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first")
	path := filepath.Join(dir, session+".queue")
	require.NoError(t, os.WriteFile(path, []byte("garbage\nnot a record\n"), 0o600))

	assert.Empty(t, pending(t, q))

	_, err := os.Stat(path)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestConfirmDropsNothingOfAFileWhoseHeaderNoLongerReads(t *testing.T) {
	dir := queueDir(t)
	q := queueIn(dir)
	appendAll(t, q, "first", "second")
	b := batch(t, q)
	damageHeader(t, dir, "garbage\n")

	confirm(t, q, b, 1)

	assert.Equal(t, []string{"first", "second"}, pending(t, q))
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
		appendAll(t, q, record(i))
	}

	records := pending(t, q)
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
	appendAll(t, q, record(0))
	for i := 1; log.Len() == 0; i++ {
		appendAll(t, q, record(i))
	}

	info, err := os.Stat(filepath.Join(dir, session+".queue"))
	require.NoError(t, err)
	assert.LessOrEqual(t, info.Size(), int64(3<<10)/2)
	assert.Greater(t, info.Size(), int64(1<<10))
}

func TestConfirmTakesABatchReadBeforeTheLimitDroppedRecords(t *testing.T) {
	q, _ := limited(queueDir(t), 1<<10)
	appendAll(t, q, record(0), record(1), record(2), record(3), record(4))
	b := batch(t, q)
	require.Len(t, b.Records, 5)
	appendAll(t, q, record(5), record(6))
	require.NotContains(t, pending(t, q), record(0))

	confirm(t, q, b, 1)
	confirm(t, q, b, 5)

	assert.Equal(t, []string{record(5), record(6)}, pending(t, q))
}

func TestAppendDropsAloneARecordLargerThanTheLimit(t *testing.T) {
	q, log := limited(queueDir(t), 1<<10)
	appendAll(t, q, "first")

	appendAll(t, q, strings.Repeat("content ", 200))

	assert.Equal(t, []string{"first"}, pending(t, q))
	assert.Contains(t, log.String(), `"session":"`+session+`"`)
	assert.Contains(t, log.String(), `"records":1`)
	assert.NotContains(t, log.String(), "content")
}

func TestAppendKeepsALargeRecordUnderTheDefaultLimit(t *testing.T) {
	q, log := limited(queueDir(t), 0)

	appendAll(t, q, strings.Repeat("x", 1<<20))

	assert.Len(t, pending(t, q), 1)
	assert.Empty(t, log.String())
}

func TestAppendKeepsTheLimitOfAFileWhoseHeaderDoesNotRead(t *testing.T) {
	dir := queueDir(t)
	q, _ := limited(dir, 2<<10)
	for i := range 13 {
		appendAll(t, q, record(i))
	}
	damageHeader(t, dir, "garbage\n")

	appendAll(t, q, record(13))

	records := pending(t, q)
	assert.Equal(t, record(13), records[len(records)-1])
	assert.NotContains(t, records, record(0))
}

// within runs do, and fails the test when it has not returned after a few seconds: a queue that
// opened or read a FIFO would block on it for good.
func within(t *testing.T, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		do()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the queue blocked")
	}
}

func TestTheQueueRefusesALinkInPlaceOfTheFileOfAQueue(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	target := filepath.Join(t.TempDir(), "elsewhere")
	require.NoError(t, os.WriteFile(target, []byte("remember-queue 1 gen 0\n"), 0o600))
	require.NoError(t, os.Symlink(target, filepath.Join(dir, session+".queue")))
	q := queueIn(dir)

	require.ErrorContains(t, q.Append(t.Context(), session, []byte("record")), "open the queue")
	_, err := q.Pending(t.Context(), session)
	require.ErrorContains(t, err, "read the queue")
	assert.Empty(t, sessions(t, q))
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "remember-queue 1 gen 0\n", string(data))
}

func TestTheQueueRefusesAFIFOInPlaceOfTheFileOfAQueue(t *testing.T) {
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, session+".queue"), 0o600))
	q := queueIn(dir)

	within(t, func() {
		require.ErrorContains(t, q.Append(t.Context(), session, []byte("record")), "open the queue")
		_, err := q.Pending(t.Context(), session)
		require.ErrorContains(t, err, "read the queue")
		assert.Empty(t, sessions(t, q))
	})
}

func TestTheQueueRefusesALinkOrAFIFOInPlaceOfTheLock(t *testing.T) {
	for name, plant := range map[string]func(path string) error{
		"a link": func(path string) error { return os.Symlink(filepath.Join(filepath.Dir(path), "..", "elsewhere"), path) },
		"a fifo": func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		dir := queueDir(t)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, plant(filepath.Join(dir, ".lock")))

		within(t, func() {
			require.ErrorContains(t, queueIn(dir).Append(t.Context(), session, []byte("record")), "open the lock", name)
		})
		_, err := os.Lstat(filepath.Join(dir, "..", "elsewhere"))
		require.ErrorIs(t, err, fs.ErrNotExist, name)
	}
}

func TestTheQueueRefusesALinkInPlaceOfTheFolder(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	require.NoError(t, os.Mkdir(elsewhere, 0o755))
	dir := queueDir(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(dir), 0o700))
	require.NoError(t, os.Symlink(elsewhere, dir))

	q := queueIn(dir)

	require.ErrorContains(t, q.Append(t.Context(), session, []byte("record")), "symbolic link")
	_, err := q.Pending(t.Context(), session)
	require.ErrorContains(t, err, "symbolic link")
	_, err = q.Sessions(t.Context())
	require.ErrorContains(t, err, "symbolic link")
	require.ErrorContains(t, q.Confirm(t.Context(), capture.Batch{
		Session: session, Records: [][]byte{[]byte("record")}, Positions: []int64{1},
	}, 1), "symbolic link")
	info, err := os.Stat(elsewhere)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o755), info.Mode().Perm())
	entries, err := os.ReadDir(elsewhere)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestConfirmRefusesABatchWhosePositionsDoNotIncrease(t *testing.T) {
	q := queueIn(queueDir(t))
	appendAll(t, q, "first", "second", "third")
	b := batch(t, q)
	for name, positions := range map[string][]int64{
		"swapped":  {b.Positions[1], b.Positions[0], b.Positions[2]},
		"repeated": {b.Positions[0], b.Positions[0], b.Positions[2]},
		"zero":     {0, b.Positions[1], b.Positions[2]},
	} {
		tampered := b
		tampered.Positions = positions

		require.ErrorIs(t, q.Confirm(t.Context(), tampered, 2), capture.ErrNotPending, name)
	}
	assert.Equal(t, []string{"first", "second", "third"}, pending(t, q))
}
