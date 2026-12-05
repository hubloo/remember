// Package store groups the writes of several repositories into one unit of work: a journal entry
// and the deletion of its raw trace land together, or neither does.
//
// Every table but those of the administration (the people and their machines) holds the memory of
// people, each row with its person_id: a repository takes the person first and scopes every query
// to it (WHERE … person_id = ?), so that no request reads the memory of another person.
package store

import (
	"context"
	"errors"
)

// ErrNested is returned when a unit of work is asked for inside another one, or when a repository
// outside the unit of work is used inside it: either would wait for the transaction of the unit
// of work, which waits for fn.
var ErrNested = errors.New("STORE_NESTED")

// Store runs units of work.
type Store interface {
	// WithTx runs fn in a unit of work, kept when fn returns nil and undone, with the error of fn,
	// when it fails or panics. fn uses only the repositories bound to tx, with the ctx it is given,
	// which marks the unit of work: WithTx and the repositories outside the unit of work refuse that
	// ctx with ErrNested. The repositories bound to tx must not be used once fn has returned.
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
	// Read runs fn in a unit of work that only reads: it sees one state of the store, as WithTx,
	// without holding back the writers, and its repositories refuse to write. The rules of the ctx
	// of WithTx apply.
	Read(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
}

// Tx is a unit of work: the repositories bound to it read and write in its transaction.
type Tx interface {
	// IDs returns the sequence of identifiers, in the unit of work.
	IDs() IDs
}

// Repository gives the repository R of a domain, the interface its domain declares, bound to a
// unit of work: fn calls it with its tx. The engine package of the domain provides it to Fx, so
// that adding a repository changes no file of the store (docs/conventions/persistence.md).
type Repository[R any] func(tx Tx) R

type unitKey struct{}

// ContextInTx returns ctx marked as running inside a unit of work: the ctx a Store gives fn.
func ContextInTx(ctx context.Context) context.Context {
	return context.WithValue(ctx, unitKey{}, true)
}

// Outside returns ErrNested when ctx runs inside a unit of work: a Store calls it before it begins
// one, and a repository outside units of work before each of its statements.
func Outside(ctx context.Context) error {
	if inside, _ := ctx.Value(unitKey{}).(bool); inside {
		return ErrNested
	}
	return nil
}
