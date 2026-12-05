package claudecode

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// blockSize is what the backward reader reads at once, at least: a turn is at the end of a
// transcript, which may hold the whole history of a long session.
const blockSize = 64 << 10

// backward reads the lines of a file from its end, the last first, so that the last turn of a long
// transcript is read without reading the turns before it.
type backward struct {
	file *os.File
	// offset is where the part of the file not read yet ends, buf the bytes read after it that are
	// not given yet: a part of a line at its start.
	offset int64
	buf    []byte
}

func openBackward(path string) (*backward, error) {
	if path == "" {
		return nil, fmt.Errorf("open the transcript: %w", fs.ErrNotExist)
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("open the transcript: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("open the transcript: %w", err)
	}
	return &backward{file: file, offset: info.Size()}, nil
}

func (b *backward) close() {
	_ = b.file.Close()
}

// next returns the line before the last one it returned, without its newline; false once it
// reached the start of the file. Empty lines are skipped.
func (b *backward) next() ([]byte, bool, error) {
	for {
		if i := bytes.LastIndexByte(b.buf, '\n'); i >= 0 {
			line := b.buf[i+1:]
			b.buf = b.buf[:i]
			if len(bytes.TrimSpace(line)) > 0 {
				return line, true, nil
			}
			continue
		}
		if b.offset == 0 {
			line := b.buf
			b.buf = nil
			return line, len(bytes.TrimSpace(line)) > 0, nil
		}
		// A line longer than a block is read in blocks as long as what is already read, so that
		// reading it costs a few copies of it rather than one per block.
		size := min(max(blockSize, int64(len(b.buf))), b.offset)
		b.offset -= size
		chunk := make([]byte, int(size)+len(b.buf))
		if _, err := b.file.ReadAt(chunk[:size], b.offset); err != nil {
			return nil, false, fmt.Errorf("read the transcript: %w", err)
		}
		copy(chunk[size:], b.buf)
		b.buf = chunk
	}
}
