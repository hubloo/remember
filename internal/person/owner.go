package person

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

func (p *people) EnsureOwner(ctx context.Context) error {
	if err := CheckName(p.opts.Owner.Name); err != nil {
		return fmt.Errorf("name the owner after the account of the server: %w", err)
	}
	if err := CheckMachineName(p.opts.Owner.Machine); err != nil {
		return fmt.Errorf("name the machine of the server after its host: %w", err)
	}
	var own Machine
	made := false
	err := p.repos.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		own, err = p.repos.Machines(tx).Own(ctx)
		if !errors.Is(err, ErrMachineNotFound) {
			return err
		}
		now := p.now()
		// A person who goes by the name of the account already becomes the owner, rather than
		// keeping the server from starting.
		owner, err := p.repos.People(tx).ByName(ctx, p.opts.Owner.Name)
		if errors.Is(err, ErrPersonNotFound) {
			owner, err = p.repos.People(tx).Add(ctx, p.opts.Owner.Name, now)
		}
		if err != nil {
			return err
		}
		own, err = p.repos.Machines(tx).Add(ctx, owner.ID, p.opts.Owner.Machine, nil, now)
		made = err == nil
		return err
	})
	if err != nil {
		return fmt.Errorf("make the owner: %w", err)
	}
	p.remember(own)
	if made {
		p.log.Info().Int64("person_id", own.PersonID).Int64("machine_id", own.ID).
			Msg("made the owner and the machine of the server")
	}
	return nil
}

// Local returns the server's own machine and its owner, read once.
func (p *people) Local(ctx context.Context) (transport.Machine, error) {
	if local := p.local.Load(); local != nil {
		return *local, nil
	}
	var own Machine
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		own, err = p.repos.Machines(tx).Own(ctx)
		return err
	})
	if errors.Is(err, ErrMachineNotFound) {
		return transport.Machine{}, ErrNoOwner
	}
	if err != nil {
		return transport.Machine{}, fmt.Errorf("find the machine of the server: %w", err)
	}
	return p.remember(own), nil
}

// remember keeps own as the server's own machine, and returns it as the transports see it.
func (p *people) remember(own Machine) transport.Machine {
	local := transport.Machine{ID: own.ID, PersonID: own.PersonID}
	p.local.Store(&local)
	return local
}
