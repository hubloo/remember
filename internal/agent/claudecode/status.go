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
	// present are the events that run a hook of Remember of their moment.
	present := map[string]bool{}
	for i := range all {
		event := all[i].key
		// editGroups edits a copy, kept by no one: it walks the handlers alone here.
		if _, _, err := editGroups(f.settings, event, all[i].value, func(handler json.RawMessage) bool {
			program, moment, ok := rec.hookOf(commandOf(handler))
			if ok && hooksAt(event) && moment == moments[event] {
				present[event] = true
				programs[program] = true
			}
			return true
		}); err != nil {
			return agent.Status{}, err
		}
	}
	for _, h := range hooks {
		if !present[h.event] && !slices.Contains(status.Missing, h.event) {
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
