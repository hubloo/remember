package person

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

// Directory is what the administration reads and changes of the people and their machines.
type Directory interface {
	// List returns the people of the server by name, each with their machines not removed, in the
	// order they joined.
	List(ctx context.Context) ([]Paired, error)
	// Find returns the person named name: ErrPersonNotFound when nobody goes by it.
	Find(ctx context.Context, name string) (Person, error)
	// RemoveMachine removes the machine of id: its requests are refused from then on, and its key
	// never pairs again; what it sent stays in the memory of its person, and the credentials it gave
	// the server leave with it, the work of its person they held running at once with the server's
	// own. ErrMachineNotFound for a machine unknown or removed already, ErrInvalidArgument for the
	// server's own machine.
	RemoveMachine(ctx context.Context, id int64) error
}

// Paired is a person with their machines, as the administration lists them.
type Paired struct {
	Person Person
	// Machines are the machines of the person not removed, in the order they joined.
	Machines []Machine
}

func (p *people) List(ctx context.Context) ([]Paired, error) {
	var people []Person
	var machines []Machine
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		if people, err = p.repos.People(tx).List(ctx); err != nil {
			return err
		}
		machines, err = p.repos.Machines(tx).List(ctx)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the people: %w", err)
	}
	of := map[int64][]Machine{}
	for _, m := range machines {
		of[m.PersonID] = append(of[m.PersonID], m)
	}
	listed := make([]Paired, 0, len(people))
	for _, person := range people {
		listed = append(listed, Paired{Person: person, Machines: of[person.ID]})
	}
	return listed, nil
}

func (p *people) Find(ctx context.Context, name string) (Person, error) {
	var found Person
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		found, err = p.repos.People(tx).ByName(ctx, name)
		return err
	})
	if err != nil {
		return Person{}, fmt.Errorf("find a person: %w", err)
	}
	return found, nil
}

func (p *people) RemoveMachine(ctx context.Context, id int64) error {
	var removed Machine
	err := p.repos.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		machines := p.repos.Machines(tx)
		var err error
		if removed, err = machines.Get(ctx, id); err != nil {
			return err
		}
		if removed.Own() {
			return fmt.Errorf("%w: the machine of the server itself is not removed: its Unix socket stands for it",
				ErrInvalidArgument)
		}
		return machines.Remove(ctx, id, p.now())
	})
	if err != nil {
		return fmt.Errorf("remove a machine: %w", err)
	}
	p.log.Info().Int64("person_id", removed.PersonID).Int64("machine_id", removed.ID).Msg("removed a machine")
	if p.opts.Releaser != nil {
		// The removal forgot the credentials the machine gave, if any (person_credentials).
		p.opts.Releaser.ReleaseHeld(removed.PersonID)
	}
	return nil
}
