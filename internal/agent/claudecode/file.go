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
	// exists says whether the file was there when it was read.
	exists bool
	// dirty says whether Remember changed the object since it was read, gone whether the file is to
	// be removed rather than written.
	dirty, gone bool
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
	f.exists = true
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

// write replaces the file at once with the object, where the file lives, or removes it.
func (f *jsonFile) write() error {
	if f.gone {
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", f.name, err)
		}
		return nil
	}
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

// lookup returns the value at a path of keys, false when a key is missing; a value on the way
// that is not an object is ErrInvalidSettings.
func (f *jsonFile) lookup(path []string) (json.RawMessage, bool, error) {
	current := f.root
	for i, key := range path {
		value, ok := current.get(key)
		if !ok {
			return nil, false, nil
		}
		if i == len(path)-1 {
			return value, true, nil
		}
		next, ok := asObject(value)
		if !ok {
			return nil, false, fmt.Errorf("%w: %s: %s is not an object", agent.ErrInvalidSettings, f.name, key)
		}
		current = next
	}
	return nil, false, nil
}

// store sets the value at a path of keys, making the objects on the way, or removes the key when
// value is nil. It returns the path of the first object it made, nil when it made none.
func (f *jsonFile) store(path []string, value json.RawMessage) ([]string, error) {
	made, err := storeIn(&f.root, path, value, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", agent.ErrInvalidSettings, f.name, err)
	}
	f.dirty = true
	return made, nil
}

func storeIn(o *object, path []string, value json.RawMessage, above []string) ([]string, error) {
	key := path[0]
	if len(path) == 1 {
		if value == nil {
			o.remove(key)
		} else {
			o.set(key, value)
		}
		return nil, nil
	}
	raw, exists := o.get(key)
	child := object{}
	if exists {
		var ok bool
		if child, ok = asObject(raw); !ok {
			return nil, fmt.Errorf("%s is not an object", key)
		}
	} else if value == nil {
		return nil, nil
	}
	here := append(append([]string{}, above...), key)
	made, err := storeIn(&child, path[1:], value, here)
	if err != nil {
		return nil, err
	}
	if !exists {
		made = here
	}
	if err := o.setValue(key, child); err != nil {
		return nil, err
	}
	return made, nil
}
