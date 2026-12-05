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
