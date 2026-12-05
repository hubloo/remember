package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// tail reads the lines a log gains past where it stood when the tail was made: what a process
// started since wrote there.
type tail struct {
	path string
	// file is the log read, nil while there is none; offset is how much of it was read.
	file    fs.FileInfo
	offset  int64
	pending []byte
}

// tailOf returns the tail of the log at path from its end now.
func tailOf(path string) (*tail, error) {
	t := &tail{path: path}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the log %s: %w", path, err)
	}
	t.file, t.offset = info, info.Size()
	return t, nil
}

// lines returns the whole lines the log gained since the last call. A log that is another file
// than the one read, or shorter, is read from its start.
func (t *tail) lines() ([]string, error) {
	read, err := t.read()
	if err != nil {
		return nil, err
	}
	t.pending = append(t.pending, read...)
	var lines []string
	for {
		end := bytes.IndexByte(t.pending, '\n')
		if end < 0 {
			return lines, nil
		}
		lines = append(lines, string(t.pending[:end]))
		t.pending = t.pending[end+1:]
	}
}

func (t *tail) read() ([]byte, error) {
	f, err := os.Open(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the log %s: %w", t.path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read the log %s: %w", t.path, err)
	}
	if t.file == nil || !os.SameFile(t.file, info) || info.Size() < t.offset {
		t.file, t.offset, t.pending = info, 0, nil
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, fmt.Errorf("read the log %s: %w", t.path, err)
	}
	read, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read the log %s: %w", t.path, err)
	}
	t.offset += int64(len(read))
	return read, nil
}
