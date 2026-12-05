package files

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// magic starts the header of a file, then its generation and the count of its lines dropped.
const magic = "remember-queue 1"

// queue is the file of a queue as read: its generation, the count of the lines of its generation
// dropped before its first, its complete lines, and the records among them.
type queue struct {
	generation string
	dropped    int64
	lines      [][]byte
	records    []record
}

// record is the data of a record and the index of its line.
type record struct {
	line int
	data []byte
}

// read reads the queue of session, empty when it has no file.
func (f *files) read(session string) (queue, error) {
	data, err := os.ReadFile(f.path(session))
	if errors.Is(err, fs.ErrNotExist) {
		return queue{}, nil
	}
	if err != nil {
		return queue{}, fmt.Errorf("read the queue of %s: %w", session, err)
	}
	return parse(data), nil
}

// parse reads the header and the complete lines of data. A file whose header does not read holds
// nothing that can be trusted, and reads as empty.
func parse(data []byte) queue {
	head, rest, found := bytes.Cut(data, []byte("\n"))
	generation, dropped, ok := readHeader(head)
	if !found || !ok {
		return queue{}
	}
	q := queue{generation: generation, dropped: dropped}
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
