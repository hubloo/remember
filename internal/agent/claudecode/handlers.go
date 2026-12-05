package claudecode

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/hubloo/remember/internal/agent"
)

// hooksKey is the key of the settings that holds the hooks: for each event, groups of handlers.
const hooksKey = "hooks"

// handler is a handler of a hook of Remember: the command Claude Code runs for the event.
type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

// wanted returns the handler of Remember for an event, nil for an event it has no hook at.
func wanted(event, program string) json.RawMessage {
	for _, h := range hooks {
		if h.event == event {
			data, _ := marshal(handler{Type: "command", Command: hookCommand(program, h.moment), Timeout: h.timeout})
			return data
		}
	}
	return nil
}

// hookCommand is the command line of the hook of a moment, the program quoted for the shell
// Claude Code runs it with.
func hookCommand(program string, moment agent.Moment) string {
	return quote(program) + " hook " + string(moment)
}

// commandOf returns the command of a handler; empty for a handler that is not a command.
func commandOf(raw json.RawMessage) string {
	h, ok := asObject(raw)
	if !ok {
		return ""
	}
	var command string
	value, _ := h.get("command")
	if json.Unmarshal(value, &command) != nil {
		return ""
	}
	return command
}

// hooksOf returns the hooks of the settings, and whether the settings have any.
func hooksOf(f *jsonFile) (object, bool, error) {
	raw, ok := f.root.get(hooksKey)
	if !ok {
		return object{}, false, nil
	}
	all, ok := asObject(raw)
	if !ok {
		return nil, false, fmt.Errorf("%w: %s: the hooks are not an object", agent.ErrInvalidSettings, f.name)
	}
	return all, true, nil
}

// editGroups keeps, in the groups of an event, the handlers keep accepts, and drops the groups it
// empties. A group or a handler of a shape Remember does not know is kept as it is.
func editGroups(f *jsonFile, event string, raw json.RawMessage, keep func(handler json.RawMessage) bool) ([]json.RawMessage, bool, error) {
	var groups []json.RawMessage
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, false, fmt.Errorf("%w: %s: the %s hooks are not a list", agent.ErrInvalidSettings, f.name, event)
	}
	edited := make([]json.RawMessage, 0, len(groups))
	changed := false
	for _, rawGroup := range groups {
		group, ok := asObject(rawGroup)
		var handlers []json.RawMessage
		if ok {
			value, _ := group.get(hooksKey)
			ok = json.Unmarshal(value, &handlers) == nil
		}
		if !ok {
			edited = append(edited, rawGroup)
			continue
		}
		kept := make([]json.RawMessage, 0, len(handlers))
		for _, h := range handlers {
			if keep(h) {
				kept = append(kept, h)
			}
		}
		if len(kept) == len(handlers) {
			edited = append(edited, rawGroup)
			continue
		}
		changed = true
		if len(kept) == 0 {
			continue
		}
		if err := group.setValue(hooksKey, kept); err != nil {
			return nil, false, err
		}
		data, err := marshal(group)
		if err != nil {
			return nil, false, err
		}
		edited = append(edited, data)
	}
	return edited, changed, nil
}

// installHooks adds the handler of Remember at each of its events, once, and removes its handlers
// from anywhere else: those of a program that moved, of an event it no longer uses.
func installHooks(f *jsonFile, program string) error {
	all, _, err := hooksOf(f)
	if err != nil {
		return err
	}
	ours := oursFor(program)
	changed := false
	installed := map[string]bool{}
	for i := 0; i < len(all); i++ {
		event := all[i].key
		want := wanted(event, program)
		groups, edited, err := editGroups(f, event, all[i].value, func(h json.RawMessage) bool {
			if !ours(commandOf(h)) {
				return true
			}
			if want != nil && !installed[event] && same(h, want) {
				installed[event] = true
				return true
			}
			return false
		})
		if err != nil {
			return err
		}
		if !edited {
			continue
		}
		changed = true
		if len(groups) == 0 && want == nil {
			all.remove(event)
			i--
			continue
		}
		if err := all.setValue(event, groups); err != nil {
			return err
		}
	}
	for _, h := range hooks {
		if installed[h.event] {
			continue
		}
		installed[h.event] = true
		changed = true
		group, err := marshal(struct {
			Hooks []json.RawMessage `json:"hooks"`
		}{Hooks: []json.RawMessage{wanted(h.event, program)}})
		if err != nil {
			return err
		}
		var groups []json.RawMessage
		if raw, ok := all.get(h.event); ok {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return fmt.Errorf("%w: %s: the %s hooks are not a list", agent.ErrInvalidSettings, f.name, h.event)
			}
		}
		if err := all.setValue(h.event, append(groups, group)); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	f.dirty = true
	return f.root.setValue(hooksKey, all)
}

// removeHooks removes the handlers of Remember from every event, and the lists of handlers and the
// hooks it leaves empty.
func removeHooks(f *jsonFile, ours func(command string) bool) error {
	all, existed, err := hooksOf(f)
	if err != nil || !existed {
		return err
	}
	changed := false
	for i := 0; i < len(all); i++ {
		event := all[i].key
		groups, edited, err := editGroups(f, event, all[i].value, func(h json.RawMessage) bool {
			return !ours(commandOf(h))
		})
		if err != nil {
			return err
		}
		if !edited {
			continue
		}
		changed = true
		if len(groups) == 0 {
			all.remove(event)
			i--
			continue
		}
		if err := all.setValue(event, groups); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	f.dirty = true
	if len(all) == 0 {
		f.root.remove(hooksKey)
		return nil
	}
	return f.root.setValue(hooksKey, all)
}

// programName is the name of the program of Remember, by which a hook is known as its own wherever
// the program lives.
const programName = "remember"

// oursFor says whether the command of a handler runs a hook of Remember: program, or any program
// named remember.
func oursFor(program string) func(command string) bool {
	return func(command string) bool {
		words, ok := splitWords(command)
		if !ok || len(words) != 3 || words[1] != "hook" {
			return false
		}
		if _, err := agent.ParseMoment(words[2]); err != nil {
			return false
		}
		return words[0] != "" && (words[0] == program || filepath.Base(words[0]) == programName)
	}
}
