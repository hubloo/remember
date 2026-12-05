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
	// present are the events that run a hook of Remember of their moment; matched, the hooks whose
	// handler is there as Setup installs it.
	present := map[string]bool{}
	matched := make([]bool, len(hooks))
	for i := range all {
		event := all[i].key
		// editGroups edits a copy, kept by no one: it walks the handlers alone here.
		if _, _, err := editGroups(f.settings, event, all[i].value, func(handler json.RawMessage) bool {
			program, moment, ok := rec.hookOf(commandOf(handler))
			if !ok {
				return true
			}
			if hooksAt(event) && moment == moments[event] {
				present[event] = true
				programs[program] = true
			}
			if j, ok := matchHook(event, handler, program, matched); ok {
				matched[j] = true
			} else {
				status.Outdated = true
			}
			return true
		}); err != nil {
			return agent.Status{}, err
		}
	}
	for i, h := range hooks {
		switch {
		case !present[h.event]:
			if !slices.Contains(status.Missing, h.event) {
				status.Missing = append(status.Missing, h.event)
			}
		case !matched[i]:
			status.Outdated = true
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
	variable, set, err := f.settings.lookup(memoryVariable)
	if err != nil {
		return agent.Status{}, err
	}
	off := ok && same(memory, memoryOff)
	status.MemoryOff = off && set && same(variable, variableOff)
	// An older Setup set memoryKey alone; a variable of any other value is the user's.
	status.MemoryOutdated = off && !set
	status.Programs = slices.Sorted(maps.Keys(programs))
	return status, nil
}
