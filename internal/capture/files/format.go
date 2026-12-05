package files

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// magic starts the header of a file, then its generation and the count of its lines dropped.
const magic = "remember-queue 1"

// queue is the file of a queue as read: its generation, the count of the lines of its generation
// dropped before its first, its complete lines, and the records among them. A file whose header
// does not read is damaged: its lines are all its complete lines, the first one included.
type queue struct {
	generation string
	dropped    int64
	lines      [][]byte
	records    []record
	damaged    bool
}

// record is the data of a record and the index of its line.
type record struct {
	line int
	data []byte
}

// read reads the queue of session, empty when it has no file.
func (f *files) read(session string) (queue, error) {
	file, err := openRegular(f.path(session), os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return queue{}, nil
	}
	if err != nil {
		return queue{}, fmt.Errorf("read the queue of %s: %w", session, err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	if err != nil {
		return queue{}, fmt.Errorf("read the queue of %s: %w", session, err)
	}
	return parse(data), nil
}

// parse reads the header and the complete lines of data. What follows its last newline is the
// part of a line a crash tore.
func parse(data []byte) queue {
	q := queue{damaged: true}
	rest := data
	head, after, found := bytes.Cut(data, []byte("\n"))
	if generation, dropped, ok := readHeader(head); found && ok {
		q = queue{generation: generation, dropped: dropped}
		rest = after
	}
	for len(rest) > 0 {
		l, after, complete := bytes.Cut(rest, []byte("\n"))
		if !complete {
			break
		}
		if data, ok := unline(l); ok {
			q.records = append(q.records, record{line: len(q.lines), data: data})
		}
		q.lines = append(q.lines, l)
		rest = after
	}
	return q
}

// salvaged returns what is worth keeping of q, whose header did not read: its records, under a
// new generation that no batch read before holds, so that no confirmation counts its lines from a
// start they lost.
func salvaged(q queue) queue {
	saved := queue{generation: rand.Text()}
	for _, r := range q.records {
		saved.records = append(saved.records, record{line: len(saved.lines), data: r.data})
		saved.lines = append(saved.lines, q.lines[r.line])
	}
	return saved
}

// headLimit bounds the header of a file: the magic, a generation, a count and a newline.
const headLimit = 128

// headerReads reports whether the first line of file is a header, reading only its first bytes.
func headerReads(file io.ReaderAt) (bool, error) {
	buf := make([]byte, headLimit)
	n, err := file.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read the header: %w", err)
	}
	head, _, found := bytes.Cut(buf[:n], []byte("\n"))
	_, _, ok := readHeader(head)
	return found && ok, nil
}

// tailChunk is how much completeEnd reads at once, backwards from the end of a file.
const tailChunk = 4 << 10

// completeEnd returns the size of file, size bytes long, up to its last newline: what follows is
// the part of a line a crash tore, which a line appended after it would be glued to, and lost
// with. It reads the last byte of the file, and further back only when a line was torn.
func completeEnd(file io.ReaderAt, size int64) (int64, error) {
	end := size
	buf := make([]byte, 1, tailChunk)
	for end > 0 {
		start := max(0, end-int64(len(buf)))
		chunk := buf[:end-start]
		if _, err := file.ReadAt(chunk, start); err != nil {
			return 0, fmt.Errorf("read the end: %w", err)
		}
		if i := bytes.LastIndexByte(chunk, '\n'); i >= 0 {
			return start + int64(i) + 1, nil
		}
		end, buf = start, buf[:tailChunk]
	}
	return 0, nil
}

func header(generation string, dropped int64) []byte {
	return []byte(magic + " " + generation + " " + strconv.FormatInt(dropped, 10) + "\n")
}

// readHeader returns the generation and the dropped count of head, the first line of a file
// without its newline, or false when it is no header.
func readHeader(head []byte) (generation string, dropped int64, ok bool) {
	fields := strings.Fields(string(head))
	if len(fields) != 4 || strings.Join(fields[:2], " ") != magic {
		return "", 0, false
	}
	dropped, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil || dropped < 0 {
		return "", 0, false
	}
	return fields[2], dropped, true
}

// line is the line of a record, without its newline: the checksum of its data, then its data in
// base64, which holds no newline whatever the record holds.
func line(data []byte) []byte {
	return fmt.Appendf(nil, "%08x %s", crc32.ChecksumIEEE(data), base64.StdEncoding.EncodeToString(data))
}

// unline returns the data of a line, or false when the line is not one line wrote whole.
func unline(l []byte) ([]byte, bool) {
	sum, encoded, found := bytes.Cut(l, []byte(" "))
	if !found || len(sum) != 8 {
		return nil, false
	}
	want, err := strconv.ParseUint(string(sum), 16, 32)
	if err != nil {
		return nil, false
	}
	data, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil || crc32.ChecksumIEEE(data) != uint32(want) {
		return nil, false
	}
	return data, true
}
