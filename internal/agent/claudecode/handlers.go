package claudecode

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/hubloo/remember/internal/agent"
)

// hooksKey is the key of the settings that holds the hooks: for each event, groups of handlers.
const hooksKey = "hooks"

// handler is a handler of a hook of Remember: the command Claude Code runs for the event.
type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
	Async   bool   `json:"async,omitempty"`
}

// handlerOf returns the handler of a hook of Remember that runs program.
func handlerOf(h hook, program string) json.RawMessage {
	data, _ := marshal(handler{Type: "command", Command: hookCommand(program, h), Timeout: h.timeout, Async: h.async})
	return data
}

// hookCommand is the command line of a hook, the program quoted for the shell Claude Code runs it
// with.
func hookCommand(program string, h hook) string {
	command := quote(program) + " hook " + string(h.moment)
	if h.local {
		command += " " + localFlag
	}
	if h.async {
		command += " " + asyncFlag
	}
	if h.watch {
		command += " " + watchFlag
	}
	return command
}

// hookWords returns the program and the moment of the words of the command of a hook of Remember,
// the flags Remember writes after them; false for any other command, such as one a user wrote with
// flags of their own.
func hookWords(words []string) (string, string, bool) {
	if len(words) < 3 || words[1] != "hook" {
		return "", "", false
	}
	for _, flag := range words[3:] {
		if flag != asyncFlag && flag != localFlag && flag != watchFlag {
			return "", "", false
		}
	}
	return words[0], words[2], true
}

// hooksAt says whether Setup installs any hook at event.
func hooksAt(event string) bool {
	return slices.ContainsFunc(hooks, func(h hook) bool { return h.event == event })
}

// matchHook returns the hook of Remember at event whose handler raw is, running program, among
// those not matched yet; false for none.
func matchHook(event string, raw json.RawMessage, program string, matched []bool) (int, bool) {
	for i, h := range hooks {
		if h.event == event && !matched[i] && same(raw, handlerOf(h, program)) {
			return i, true
		}
	}
	return 0, false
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

// installHooks adds the handler of each hook of Remember, once, and removes its other handlers:
// those of a program that moved, of an older setup, of an event it no longer uses.
func installHooks(f *jsonFile, rec *record, program string) error {
	all, existed, err := hooksOf(f)
	if err != nil {
		return err
	}
	changed := false
	installed := make([]bool, len(hooks))
	for i := 0; i < len(all); i++ {
		event := all[i].key
		groups, edited, err := editGroups(f, event, all[i].value, func(h json.RawMessage) bool {
			if !rec.ours(commandOf(h)) {
				return true
			}
			j, ok := matchHook(event, h, program, installed)
			if ok {
				installed[j] = true
			}
			return ok
		})
		if err != nil {
			return err
		}
		if !edited {
			continue
		}
		changed = true
		if len(groups) == 0 && !hooksAt(event) {
			all.remove(event)
			i--
			continue
		}
		if err := all.setValue(event, groups); err != nil {
			return err
		}
	}
	for i, h := range hooks {
		if installed[i] {
			continue
		}
		changed = true
		group, err := marshal(struct {
			Hooks []json.RawMessage `json:"hooks"`
		}{Hooks: []json.RawMessage{handlerOf(h, program)}})
		if err != nil {
			return err
		}
		var groups []json.RawMessage
		if raw, ok := all.get(h.event); ok {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return fmt.Errorf("%w: %s: the %s hooks are not a list", agent.ErrInvalidSettings, f.name, h.event)
			}
		} else {
			rec.created(place{Path: []string{hooksKey, h.event}})
		}
		if err := all.setValue(h.event, append(groups, group)); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	if !existed {
		rec.created(place{Path: []string{hooksKey}})
	}
	f.dirty = true
	return f.root.setValue(hooksKey, all)
}

// removeHooks removes the handlers of Remember from every event, and returns the places it took
// any from.
func removeHooks(f *jsonFile, ours func(command string) bool) ([]place, error) {
	all, existed, err := hooksOf(f)
	if err != nil || !existed {
		return nil, err
	}
	var touched []place
	for i := range all {
		event := all[i].key
		groups, edited, err := editGroups(f, event, all[i].value, func(h json.RawMessage) bool {
			return !ours(commandOf(h))
		})
		if err != nil {
			return nil, err
		}
		if !edited {
			continue
		}
		if err := all.setValue(event, groups); err != nil {
			return nil, err
		}
		touched = append(touched, place{Path: []string{hooksKey, event}})
	}
	if len(touched) == 0 {
		return nil, nil
	}
	f.dirty = true
	return append(touched, place{Path: []string{hooksKey}}), f.root.setValue(hooksKey, all)
}
