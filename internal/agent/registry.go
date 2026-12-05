package agent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ErrUnknownAgent is returned for an agent Remember has no implementation of.
var ErrUnknownAgent = errors.New("UNKNOWN_AGENT")

// Registry finds an agent by its name, as the command line gives it.
type Registry interface {
	// Get returns the agent of name, or ErrUnknownAgent.
	Get(name string) (Agent, error)
	// Names returns the names of the agents, sorted.
	Names() []string
}

type registry struct {
	agents map[string]Agent
}

// NewRegistry returns the registry of agents; the last one of a name wins.
func NewRegistry(agents []Agent) Registry {
	byName := make(map[string]Agent, len(agents))
	for _, a := range agents {
		byName[a.Name()] = a
	}
	return &registry{agents: byName}
}

func (r *registry) Get(name string) (Agent, error) {
	a, ok := r.agents[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q, known: %v", ErrUnknownAgent, name, r.Names())
	}
	return a, nil
}

func (r *registry) Names() []string {
	return slices.Sorted(maps.Keys(r.agents))
}
