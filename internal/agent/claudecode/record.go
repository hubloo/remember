package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/hubloo/remember/internal/agent"
)

// programName is the name of the program of Remember, by which a hook or a server is known as its
// own even when the record of Setup is lost.
const programName = "remember"

// record is what Setup changed in the files of Claude Code, for Remove to put it back. It lives in
// the state folder of Remember, never in the files of Claude Code, which a repository of dotfiles
// may share between machines. There is one record for each folder of settings: Setup run with
// another CLAUDE_CONFIG_DIR changes other files.
type record struct {
	// Folder is the folder of the settings the record is of; empty for ~/.claude.
	Folder string `json:"folder,omitempty"`
	// Program is the program Setup installed last.
	Program string `json:"program"`
	// Keys are the values Setup set, and what they were before.
	Keys []saved `json:"keys,omitempty"`
	// Created are the objects and lists Setup made to hold what it added, which Remove removes once
	// they hold nothing more.
	Created []place `json:"created,omitempty"`
	// Registered says whether Setup registered the MCP server of Remember, which Remove
	// unregisters while it runs Program; Replaced is the server of the same name it replaced,
	// which Remove registers back then.
	Registered bool            `json:"registered,omitempty"`
	Replaced   json.RawMessage `json:"replaced,omitempty"`
}

// place is a key of the settings, by its path from the top of the file; the file itself for no
// path.
type place struct {
	Path []string `json:"path"`
}

func (p place) is(other place) bool {
	return slices.Equal(p.Path, other.Path)
}

// saved is a value Setup set and the value it replaced.
type saved struct {
	place
	// Before is the value before Setup; none when the key was not there.
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after"`
}

// recordPath is the file of the record of the folder of the settings: claude-code.json for
// ~/.claude, named after a digest of the folder for another.
func (c *claudeCode) recordPath() string {
	if c.folders.State == "" {
		return ""
	}
	if c.folders.Config == "" {
		return filepath.Join(c.folders.State, name+".json")
	}
	digest := sha256.Sum256([]byte(c.folders.Config))
	return filepath.Join(c.folders.State, name+"-"+hex.EncodeToString(digest[:6])+".json")
}

// readRecord reads the record of Setup; an empty one, not found, when there is none.
func (c *claudeCode) readRecord() (*record, bool, error) {
	rec := &record{}
	path := c.recordPath()
	if path == "" {
		return rec, false, nil
	}
	data, err := os.ReadFile(filepath.Clean(path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return rec, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("read what setup changed: %w", err)
	}
	if err := json.Unmarshal(data, rec); err != nil {
		return nil, false, fmt.Errorf("read what setup changed in %s: %w", path, err)
	}
	return rec, true, nil
}

func (c *claudeCode) writeRecord(data []byte) error {
	path := c.recordPath()
	if path == "" {
		return agent.ErrNoState
	}
	return writeAtomically(path, append(data, '\n'), 0o600)
}

func (c *claudeCode) deleteRecord() error {
	path := c.recordPath()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("forget what setup changed: %w", err)
	}
	return nil
}

// isProgram says whether a path runs the program of Remember: the one Setup installed, or any
// named remember.
func (r *record) isProgram(path string) bool {
	return path != "" && (path == r.Program || filepath.Base(path) == programName)
}

// ours says whether the command of a handler of a hook runs a hook of Remember.
func (r *record) ours(command string) bool {
	_, _, ok := r.hookOf(command)
	return ok
}

// hookOf returns the program and the moment of the command of a handler that runs a hook of
// Remember; false for any other command.
func (r *record) hookOf(command string) (string, agent.Moment, bool) {
	words, ok := splitWords(command)
	if !ok {
		return "", "", false
	}
	program, named, ok := hookWords(words)
	if !ok || !r.isProgram(program) {
		return "", "", false
	}
	moment, err := agent.ParseMoment(named)
	if err != nil {
		return "", "", false
	}
	return program, moment, true
}

// created adds a place Setup made, once.
func (r *record) created(p place) {
	if !slices.ContainsFunc(r.Created, p.is) {
		r.Created = append(r.Created, p)
	}
}

// set sets a key of the settings to a value, keeping what it was the first time Setup changed it.
func (r *record) set(target *jsonFile, path []string, value json.RawMessage) error {
	current, ok, err := target.lookup(path)
	if err != nil {
		return err
	}
	if ok && same(current, value) {
		return nil
	}
	p := place{Path: path}
	if i := slices.IndexFunc(r.Keys, func(s saved) bool { return s.is(p) }); i >= 0 {
		r.Keys[i].After = value
	} else {
		s := saved{place: p, After: value}
		if ok {
			s.Before = current
		}
		r.Keys = append(r.Keys, s)
	}
	made, err := target.store(path, value)
	if err != nil {
		return err
	}
	if made != nil {
		r.created(place{Path: made})
	}
	return nil
}

// restore puts back the value a key had before Setup, unless the user changed it since: it is
// theirs then.
func (s saved) restore(target *jsonFile) error {
	current, ok, err := target.lookup(s.Path)
	if err != nil || !ok || !same(current, s.After) {
		return err
	}
	if len(s.Before) == 0 {
		_, err = target.store(s.Path, nil)
	} else {
		_, err = target.store(s.Path, s.Before)
	}
	return err
}

// prune removes the places Setup made that hold nothing more, the deepest first.
func (r *record) prune(target *jsonFile) error {
	places := slices.Clone(r.Created)
	slices.SortStableFunc(places, func(a, b place) int { return len(b.Path) - len(a.Path) })
	for _, p := range places {
		if len(p.Path) == 0 {
			if target.exists && len(target.root) == 0 {
				target.dirty, target.gone = true, true
			}
			continue
		}
		value, ok, err := target.lookup(p.Path)
		if err != nil {
			return err
		}
		if ok && empty(value) {
			if _, err := target.store(p.Path, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// empty says whether a JSON value is an empty object or list.
func empty(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch v := v.(type) {
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	default:
		return false
	}
}
