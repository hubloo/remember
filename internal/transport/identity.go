package transport

import (
	"bytes"
	"context"
)

// Kind is who a request comes from, as the transport that carried it proved.
type Kind int

const (
	// KindNone is a request no transport identified: no handler is ever given one.
	KindNone Kind = iota
	// KindLocal is a request of a process of the server's own account, over the Unix socket: the
	// administration, and the clients of that account. It acts for the owner, from the server's own
	// machine.
	KindLocal
	// KindMachine is a request of a paired machine, proved by its key.
	KindMachine
	// KindJoining is a request of a machine the server does not know yet, proved by its key and let
	// in while a pairing code is pending: it reaches the join of its listener alone, never its
	// routes.
	KindJoining
)

// Machine is a machine of the server.
type Machine struct {
	// ID identifies the machine.
	ID int64
	// PersonID identifies the person the machine is paired for: every request of the machine acts
	// for that person alone.
	PersonID int64
}

// known tells whether m names a machine and its person.
func (m Machine) known() bool {
	return m.ID > 0 && m.PersonID > 0
}

// Identity is who a request comes from: what a handler reads to know whom it serves.
type Identity struct {
	Kind Kind
	// Machine is the machine of a KindLocal or a KindMachine request, and the person it acts for.
	Machine Machine
	// Key is the public key a request of KindMachine or KindJoining proved it holds, the DER of its
	// SubjectPublicKeyInfo: for a joining machine, the one key it may pair. The server's own
	// machine has none.
	Key []byte
}

// valid tells whether the identity says all its kind needs, and nothing another kind would: anything
// else is no one.
func (id Identity) valid() bool {
	switch id.Kind {
	case KindLocal:
		return id.Machine.known() && len(id.Key) == 0
	case KindMachine:
		return id.Machine.known() && len(id.Key) > 0
	case KindJoining:
		return id.Machine == Machine{} && len(id.Key) > 0
	case KindNone:
		return false
	}
	return false
}

// identityKey is the key of the identity in the context of a request.
type identityKey struct{}

// WithIdentity returns ctx carrying the identity of a request.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// IdentityFrom returns the identity WithIdentity put in ctx, of the server's own account or of a
// paired machine, its key a copy, or ErrUnauthenticated: when there is none, when it does not say
// all its kind needs, and for a joining machine, which no route serves. A handler reached without
// its transport identifying the request serves no one.
func IdentityFrom(ctx context.Context) (Identity, error) {
	id, _ := ctx.Value(identityKey{}).(Identity)
	if !id.valid() || id.Kind == KindJoining {
		return Identity{}, ErrUnauthenticated
	}
	id.Key = bytes.Clone(id.Key)
	return id, nil
}

// JoiningKeyFrom returns the key a joining machine proved it holds, the DER of its
// SubjectPublicKeyInfo, for the join to check it is the key it pairs; ErrUnauthenticated for any
// other request.
func JoiningKeyFrom(ctx context.Context) ([]byte, error) {
	id, _ := ctx.Value(identityKey{}).(Identity)
	if !id.valid() || id.Kind != KindJoining {
		return nil, ErrUnauthenticated
	}
	return bytes.Clone(id.Key), nil
}
