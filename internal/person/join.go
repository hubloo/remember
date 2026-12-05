package person

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/store"
)

// JoinRequest is a machine asking to be paired with a pairing code.
type JoinRequest struct {
	// CodeID is the identifier of the code.
	CodeID string
	// Secret is the secret of the code, whose SHA-256 the server compares with the hash it keeps.
	Secret []byte
	// MachineName is the name of the machine, such as its host name (CheckMachineName).
	MachineName string
	// PublicKey is the key of the machine: the DER of the SubjectPublicKeyInfo of a P-256 key, in
	// its one standard encoding (keystore.ParsePublicKey).
	PublicKey []byte
	// ProvedKey is the key the transport proved the machine holds, the DER of its
	// SubjectPublicKeyInfo (transport.JoiningKeyFrom): in mtls, the key of its certificate. It must
	// be PublicKey: a join whose transport proved no key, or another one, is refused, so that
	// nobody pairs a key they do not hold.
	ProvedKey []byte
}

// Joined is a machine paired.
type Joined struct {
	// Person is the person the machine acts for from now on.
	Person Person
	// Machine is the machine, as the administration lists it.
	Machine Machine
}

// errRefused marks the reasons a join is refused, which the log tells apart and the answer never
// does: none of them names the code.
var errRefused = errors.New("join refused")

var (
	errUnknownCode = fmt.Errorf("%w: unknown code", errRefused)
	errWrongSecret = fmt.Errorf("%w: wrong secret", errRefused)
	errUsedCode    = fmt.Errorf("%w: code used", errRefused)
	errExpiredCode = fmt.Errorf("%w: code expired", errRefused)
	errBurntCode   = fmt.Errorf("%w: code burnt", errRefused)
	errUnprovedKey = fmt.Errorf("%w: key not proved by the transport", errRefused)
)

func (p *people) Join(ctx context.Context, req JoinRequest) (Joined, error) {
	if err := CheckMachineName(req.MachineName); err != nil {
		return Joined{}, err
	}
	if _, err := keystore.ParsePublicKey(req.PublicKey); err != nil {
		return Joined{}, fmt.Errorf("%w: the public key is not the SubjectPublicKeyInfo of a P-256 key in its standard encoding",
			ErrInvalidArgument)
	}
	hash := sha256.Sum256(req.Secret)
	var joined Joined
	wrongSecret := false
	err := p.repos.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		codes := p.repos.Codes(tx)
		now := p.now()
		code, err := codes.Get(ctx, req.CodeID)
		known := err == nil
		if err != nil && !errors.Is(err, ErrCodeNotFound) {
			return err
		}
		// Compared even for a code unknown, against the zero hash of the zero Code, so that the time
		// of the answer tells nothing.
		right := subtle.ConstantTimeCompare(hash[:], code.SecretHash[:]) == 1
		switch {
		case !known:
			return errUnknownCode
		case !right:
			// The unit of work is kept, so that the count holds.
			wrongSecret = true
			return codes.Fail(ctx, code.ID)
		case !code.UsedAt.IsZero():
			return errUsedCode
		case !now.Before(code.ExpiresAt):
			return errExpiredCode
		case code.FailedAttempts >= MaxFailedAttempts:
			return errBurntCode
		case len(req.ProvedKey) == 0 || !bytes.Equal(req.ProvedKey, req.PublicKey):
			return errUnprovedKey
		}
		person, err := p.repos.People(tx).Get(ctx, code.PersonID)
		if err != nil {
			return err
		}
		machine, err := p.repos.Machines(tx).Add(ctx, code.PersonID, req.MachineName, req.PublicKey, now)
		if err != nil {
			return err
		}
		// The write lock of the unit of work keeps two joins from both reading the code unused; a
		// store that does not would find it used here, and undo the machine.
		err = codes.Use(ctx, code.ID, now)
		if errors.Is(err, ErrCodeNotFound) {
			return errUsedCode
		}
		if err != nil {
			return err
		}
		joined = Joined{Person: person, Machine: machine}
		return nil
	})
	if err == nil && wrongSecret {
		err = errWrongSecret
	}
	switch {
	case errors.Is(err, errRefused):
		p.log.Info().Str("reason", err.Error()).Msg("refused a join")
		return Joined{}, ErrPairingRefused
	case errors.Is(err, ErrKeyRegistered):
		// Only the holder of the right secret, whose transport proved the key, learns it, and may
		// pair the machine with a new key.
		p.log.Info().Str("reason", "key registered").Msg("refused a join")
		return Joined{}, fmt.Errorf("%w: %w", ErrPairingRefused, ErrKeyRegistered)
	case err != nil:
		return Joined{}, fmt.Errorf("pair a machine: %w", err)
	}
	p.log.Info().Int64("person_id", joined.Person.ID).Int64("machine_id", joined.Machine.ID).Msg("paired a machine")
	return joined, nil
}
