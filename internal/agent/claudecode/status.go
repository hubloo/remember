package claudecode

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/hubloo/remember/internal/agent"
)

func (c *claudeCode) Status(context.Context) (agent.Status, error) {
	rec, _, err := c.readRecord()
	if err != nil {
		return agent.Status{}, err
	}
	f, err := c.readFiles()
	if err != nil {
		return agent.Status{}, err
	}
	all, _, err := hooksOf(f.settings)
	if err != nil {
		return agent.Status{}, err
	}
	status := agent.Status{Files: []string{f.settings.name, f.config.name}}
	programs := map[string]bool{}
	for _, h := range hooks {
		found := false
		if raw, ok := all.get(h.event); ok {
			// editGroups edits a copy, kept by no one: it walks the handlers alone here.
			if _, _, err := editGroups(f.settings, h.event, raw, func(handler json.RawMessage) bool {
				if program, ok := rec.hookOf(commandOf(handler), h.moment); ok {
					found = true
					programs[program] = true
				}
				return true
			}); err != nil {
				return agent.Status{}, err
			}
		}
		if !found {
			status.Missing = append(status.Missing, h.event)
		}
	}
	if run := runOf(f.server); rec.isProgram(run) {
		status.Server = true
		programs[run] = true
	}
	memory, ok, err := f.settings.lookup(memoryKey)
	if err != nil {
		return agent.Status{}, err
	}
	status.MemoryOff = ok && same(memory, memoryOff)
	status.Programs = slices.Sorted(maps.Keys(programs))
	return status, nil
}

// hookOf returns the program a handler runs the hook of moment of, when it runs Remember's.
func (r *record) hookOf(command string, moment agent.Moment) (string, bool) {
	words, ok := splitWords(command)
	if !ok || len(words) != 3 || words[1] != "hook" || words[2] != string(moment) || !r.isProgram(words[0]) {
		return "", false
	}
	return words[0], true
}
