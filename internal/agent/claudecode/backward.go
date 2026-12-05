package claudecode

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// blockSize is what the backward reader reads at once, at least.
const blockSize = 256 << 10

// backward reads the lines of a file from its end, the last first, in a buffer it reuses: a line
// it returns is valid until the next one. It finds the ends of the lines of a block from its
// start, which is far faster than from its end, and gives them from the last.
type backward struct {
	file *os.File
	// offset is where the part of the file not read yet ends. buf holds the bytes read after it
	// whose lines are not all given: those before end, a part of a line at its start, then lines
	// that each end at one of ends. store is the buffer buf lies in.
	offset int64
	buf    []byte
	end    int
	ends   []int
	store  []byte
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
		if n := len(b.ends); n > 0 {
			at := b.ends[n-1]
			b.ends = b.ends[:n-1]
			line := b.buf[at+1 : b.end]
			b.end = at
			if len(bytes.TrimSpace(line)) > 0 {
				return line, true, nil
			}
			continue
		}
		if b.offset == 0 {
			line := b.buf[:b.end]
			b.end = 0
			return line, len(bytes.TrimSpace(line)) > 0, nil
		}
		if err := b.read(); err != nil {
			return nil, false, err
		}
	}
}

// read reads the block before what it read, in front of the part of a line left at its start. A
// line longer than a block is read in blocks as long as what is already read, so that reading it
// costs a few copies of it rather than one per block.
func (b *backward) read() error {
	left := b.end
	size := int(min(max(blockSize, int64(left)), b.offset))
	need := size + left
	if cap(b.store) < need {
		store := make([]byte, need)
		copy(store[size:], b.buf[:left])
		b.store = store
	} else {
		// buf lies at the start of store: the copy moves its part of a line after the block.
		b.store = b.store[:need]
		copy(b.store[size:], b.buf[:left])
	}
	b.offset -= int64(size)
	if _, err := b.file.ReadAt(b.store[:size], b.offset); err != nil {
		return fmt.Errorf("read the transcript: %w", err)
	}
	b.buf, b.end = b.store, need
	b.ends = b.ends[:0]
	for i := 0; i < size; {
		k := bytes.IndexByte(b.buf[i:size], '\n')
		if k < 0 {
			break
		}
		b.ends = append(b.ends, i+k)
		i += k + 1
	}
	return nil
}
