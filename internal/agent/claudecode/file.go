package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/hubloo/remember/internal/agent"
)

// defaultIndent is how Claude Code indents the files it writes.
const defaultIndent = "  "

// jsonFile is a file of Claude Code that holds a JSON object, as it was read, so that writing it
// back keeps everything Remember does not change: the order of the keys, the values as written,
// the indentation, the final newline, the mode, and the file a link points to.
type jsonFile struct {
	// name is the path Claude Code reads, path where the file lives: the same, or the file the link
	// points to (a repository of dotfiles).
	name, path string
	mode       fs.FileMode
	indent     string
	newline    bool
	root       object
	// dirty says whether Remember changed the object since it was read.
	dirty bool
}

// readJSONFile reads the object of a file; an empty object when the file does not exist or holds
// only spaces. A file that holds something else is ErrInvalidSettings.
func readJSONFile(name string) (*jsonFile, error) {
	f := &jsonFile{name: name, path: name, mode: 0o600, indent: defaultIndent, newline: true, root: object{}}
	if target, err := filepath.EvalSymlinks(name); err == nil {
		f.path = target
	}
	data, err := os.ReadFile(filepath.Clean(f.path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if info, err := os.Stat(f.path); err == nil {
		f.mode = info.Mode().Perm()
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return f, nil
	}
	if err := json.Unmarshal(trimmed, &f.root); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", agent.ErrInvalidSettings, name, err)
	}
	f.indent = indentOf(trimmed)
	f.newline = bytes.HasSuffix(data, []byte("\n"))
	return f, nil
}

// indentOf returns the indentation of the first key of an object written on several lines, the
// default for an object written on one.
func indentOf(data []byte) string {
	i := bytes.IndexByte(data, '\n')
	if i < 0 {
		return defaultIndent
	}
	line := data[i+1:]
	indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
	if len(indent) == 0 {
		return defaultIndent
	}
	return string(indent)
}

// encode writes the object as the file holds it.
func (f *jsonFile) encode() ([]byte, error) {
	compact, err := marshal(f.root)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := json.Indent(&b, compact, "", f.indent); err != nil {
		return nil, fmt.Errorf("write JSON: %w", err)
	}
	if f.newline {
		b.WriteByte('\n')
	}
	return b.Bytes(), nil
}

// write replaces the file at once with the object, where the file lives.
func (f *jsonFile) write() error {
	data, err := f.encode()
	if err != nil {
		return err
	}
	return writeAtomically(f.path, data, f.mode)
}

// writeAtomically replaces a file at once, so that Claude Code never reads half of it.
func writeAtomically(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("make %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
