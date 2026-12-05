// Package person keeps the people of the server and their machines (docs/api.md): the owner the
// server makes for its account at its first start, with the server's own machine; the pairing codes
// the administration makes over the Unix socket; the join of a machine with one over the network;
// and the machine and the person each request of a transport acts for.
package person

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

var (
	// ErrInvalidArgument is returned for a request that is not valid as it is; its text says why.
	ErrInvalidArgument = errors.New("INVALID_ARGUMENT")
	// ErrPairingRefused is returned for a join the server refuses: a code unknown, used, expired or
	// burnt, a wrong secret, a key that is not the one the transport proved, or a key registered
	// already. The network answers each alike, so that nobody learns which.
	ErrPairingRefused = errors.New("PAIRING_REFUSED")
	// ErrNetworkOff is returned when making a pairing code while the network is off: a machine
	// would have nowhere to join.
	ErrNetworkOff = errors.New("NETWORK_OFF")
	// ErrPublicURLMissing is returned when making a pairing code without the public URL of the
	// server, which the code carries to the machine.
	ErrPublicURLMissing = errors.New("PUBLIC_URL_MISSING")
	// ErrNoOwner is returned when the server has not made its owner yet, which it does as it starts.
	ErrNoOwner = errors.New("NO_OWNER")
	// ErrPersonNotFound is returned for a person the server does not know.
	ErrPersonNotFound = errors.New("PERSON_NOT_FOUND")
	// ErrMachineNotFound is returned for a machine the server does not know, or has removed.
	ErrMachineNotFound = errors.New("MACHINE_NOT_FOUND")
	// ErrNameTaken is returned when adding a person under the name of another.
	ErrNameTaken = errors.New("NAME_TAKEN")
	// ErrKeyRegistered is returned when registering a key a machine holds, or held until it was
	// removed: a key removed may be in the wrong hands, and never pairs again.
	ErrKeyRegistered = errors.New("KEY_REGISTERED")
	// ErrCodeNotFound is returned for a pairing code the server does not know.
	ErrCodeNotFound = errors.New("CODE_NOT_FOUND")
)

const (
	// CodeLifetime is how long a pairing code serves after it is made.
	CodeLifetime = 10 * time.Minute
	// MaxFailedAttempts is how many wrong secrets burn a pairing code: a secret of SecretSize random
	// bytes is never guessed, and a code someone guesses at pairs nobody.
	MaxFailedAttempts = 5
	// SecretSize is the size of the secret of a pairing code, in bytes.
	SecretSize = 32
)

// Person is someone whose memory the server keeps.
type Person struct {
	// ID identifies the person, from a sequence of its own that never gives an id twice.
	ID int64
	// Name is the name the administration knows the person by, unique on the server.
	Name string
	// CreatedAt is when the server made the person.
	CreatedAt time.Time
}

// Machine is a machine paired with the server for a person, or the server's own machine.
type Machine struct {
	// ID identifies the machine, from a sequence of its own that never gives an id twice.
	ID int64
	// PersonID is the person the requests of the machine act for.
	PersonID int64
	// Name is the name the machine joined with, such as its host name; for the server's own
	// machine, the name of the host of the server.
	Name string
	// PublicKey is the public key the machine proves, the DER of its SubjectPublicKeyInfo; nil for
	// the server's own machine, which proves none: its Unix socket stands for it.
	PublicKey []byte
	// JoinedAt is when the machine joined; for the server's own machine, when the server first
	// started.
	JoinedAt time.Time
	// LastSeenAt is when the machine last made a request, to the minute the server records it at;
	// zero when it made none since it joined.
	LastSeenAt time.Time
}

// Own tells whether m is the server's own machine, the one machine without a key.
func (m Machine) Own() bool {
	return len(m.PublicKey) == 0
}

// KeyID returns the key id of the key of m, as the administration lists it: the SHA-256 of its DER
// in base64url without padding; empty for the server's own machine.
func (m Machine) KeyID() string {
	if m.Own() {
		return ""
	}
	return transport.FingerprintOf(m.PublicKey).String()
}

// Code is what the server keeps of a pairing code: never the code itself, whose secret it knows
// by its SHA-256 alone.
type Code struct {
	// ID is the identifier the code carries.
	ID string
	// PersonID is the person the code pairs a machine for.
	PersonID int64
	// SecretHash is the SHA-256 of the secret of the code.
	SecretHash [sha256.Size]byte
	// CreatedAt is when the administration made the code.
	CreatedAt time.Time
	// ExpiresAt is when the code stops serving, unless a machine joined with it before.
	ExpiresAt time.Time
	// UsedAt is when a machine joined with the code; zero while none has.
	UsedAt time.Time
	// FailedAttempts counts the joins with the code whose secret was wrong.
	FailedAttempts int
}

// PersonRepository keeps the people of the server: the administration alone reads across them.
type PersonRepository interface {
	// Add adds a person named name, made at createdAt: ErrNameTaken when another goes by name.
	Add(ctx context.Context, name string, createdAt time.Time) (Person, error)
	// Get returns the person of id: ErrPersonNotFound when there is none.
	Get(ctx context.Context, id int64) (Person, error)
	// ByName returns the person named name: ErrPersonNotFound when nobody goes by it.
	ByName(ctx context.Context, name string) (Person, error)
	// List returns every person, by name.
	List(ctx context.Context) ([]Person, error)
}

// MachineRepository keeps the machines of the people, removed ones included, so that the records
// that name a machine still do, and its key never pairs again.
type MachineRepository interface {
	// Add registers a machine of the person personID named name, joined at joinedAt, with
	// publicKey, the DER of its SubjectPublicKeyInfo, or without a key for the server's own
	// machine. ErrKeyRegistered when a machine holds publicKey, removed or not, or, without a key,
	// when the server has its own machine already; ErrPersonNotFound for a person it does not know.
	Add(ctx context.Context, personID int64, name string, publicKey []byte, joinedAt time.Time) (Machine, error)
	// Get returns the machine of id: ErrMachineNotFound when there is none, or it was removed.
	Get(ctx context.Context, id int64) (Machine, error)
	// ByKey returns the machine that holds publicKey: ErrMachineNotFound when none does, or the one
	// that did was removed.
	ByKey(ctx context.Context, publicKey []byte) (Machine, error)
	// Own returns the server's own machine: ErrMachineNotFound until the server made it.
	Own(ctx context.Context) (Machine, error)
	// OfPerson returns the machines of the person personID not removed, in the order they joined.
	OfPerson(ctx context.Context, personID int64) ([]Machine, error)
	// List returns the machines not removed, of every person, in the order they joined.
	List(ctx context.Context) ([]Machine, error)
	// Remove removes the machine of id at removedAt: ErrMachineNotFound when there is none, or it
	// was removed already.
	Remove(ctx context.Context, id int64, removedAt time.Time) error
	// MarkSeen marks the machine of id of the person personID seen at seenAt, unless it was seen
	// later already, so that a time written late never moves it back: ErrMachineNotFound when the
	// person has no such machine, or it was removed.
	MarkSeen(ctx context.Context, personID, id int64, seenAt time.Time) error
}

// CodeRepository keeps what the server knows of the pairing codes.
type CodeRepository interface {
	// Add keeps code, under an ID no other code has; ErrPersonNotFound for a person it does not
	// know.
	Add(ctx context.Context, code Code) error
	// Get returns the code of id: ErrCodeNotFound when there is none.
	Get(ctx context.Context, id string) (Code, error)
	// Fail counts a wrong secret given for the code of id: ErrCodeNotFound when there is none.
	Fail(ctx context.Context, id string) error
	// Use marks the code of id used at usedAt: ErrCodeNotFound when there is none, or it was used
	// already, so that two joins never both use one code.
	Use(ctx context.Context, id string, usedAt time.Time) error
	// Pending tells whether a code is pending at now: one that may still pair a machine, unused,
	// expiring after now, and not burnt by MaxFailedAttempts wrong secrets.
	Pending(ctx context.Context, now time.Time) (bool, error)
	// Prune forgets the codes no longer pending at now.
	Prune(ctx context.Context, now time.Time) error
}

// Repositories are the repositories of the people, each bound to the units of work of Store by
// the module of its implementation.
type Repositories struct {
	Store    store.Store
	People   store.Repository[PersonRepository]
	Machines store.Repository[MachineRepository]
	Codes    store.Repository[CodeRepository]
}
