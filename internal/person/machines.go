package person

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

// ByKey reads the machine of publicKey at every call, so that a machine removed is refused at its
// next request.
func (p *people) ByKey(ctx context.Context, publicKey []byte) (transport.Machine, error) {
	var m Machine
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		m, err = p.repos.Machines(tx).ByKey(ctx, publicKey)
		return err
	})
	if errors.Is(err, ErrMachineNotFound) {
		return transport.Machine{}, transport.ErrUnknownMachine
	}
	if err != nil {
		return transport.Machine{}, fmt.Errorf("find the machine of a key: %w", err)
	}
	return transport.Machine{ID: m.ID, PersonID: m.PersonID}, nil
}

// Names reads the machines of the person in a unit of work of its own: the recap asks for them
// outside its own.
func (p *people) Names(ctx context.Context, personID int64) (map[int64]string, error) {
	var machines []Machine
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		machines, err = p.repos.Machines(tx).OfPerson(ctx, personID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("name the machines of a person: %w", err)
	}
	names := make(map[int64]string, len(machines))
	for _, m := range machines {
		names[m.ID] = m.Name
	}
	return names, nil
}
