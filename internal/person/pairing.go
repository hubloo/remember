package person

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// codeIDSize is the size of the identifier of a pairing code, in random bytes: nobody names a
// code they were not given, and burns it with wrong secrets.
const codeIDSize = 16

// Pairing pairs machines with the server for its people.
type Pairing interface {
	// CreateCode makes a pairing code for the person named name: the owner when name is empty, the
	// person who goes by name, or a new person it makes under it. The code serves once and expires
	// CodeLifetime after it is made; the server keeps the SHA-256 of its secret alone, and gives
	// the code once, here. ErrNetworkOff while the network is off, ErrPublicURLMissing without the
	// public URL of the server, ErrInvalidArgument for a name CheckName refuses.
	CreateCode(ctx context.Context, name string) (Issued, error)
	// Join pairs a machine with a pairing code, for the person the code was made for, and uses the
	// code. ErrInvalidArgument for a request CheckMachineName or keystore.ParsePublicKey refuses,
	// before the code is looked at; then ErrPairingRefused alike for a code unknown, used, expired
	// or burnt, a wrong secret, and a key the transport did not prove, none or another one. A key
	// registered already is refused too, with ErrPairingRefused wrapping ErrKeyRegistered: only
	// the holder of the right secret, whose transport proved the key, learns it. A wrong secret
	// counts towards the MaxFailedAttempts that burn the code; nothing else changes a code but a
	// join that succeeds.
	Join(ctx context.Context, req JoinRequest) (Joined, error)
}

// Issued is a pairing code as the administration hands it to a machine.
type Issued struct {
	// Text is the code (EncodeCode), given this once: never logged, and kept by the server as the
	// SHA-256 of its secret alone.
	Text string
	// ExpiresAt is when the code stops serving, unless a machine joined with it before.
	ExpiresAt time.Time
	// Person is the person the code pairs a machine for.
	Person Person
}

func (p *people) CreateCode(ctx context.Context, name string) (Issued, error) {
	mode := codeMode(p.opts.Network.Mode)
	if mode == rememberv1.NetworkMode_NETWORK_MODE_UNSPECIFIED {
		return Issued{}, ErrNetworkOff
	}
	if p.opts.Network.PublicURL == "" {
		return Issued{}, ErrPublicURLMissing
	}
	if name != "" {
		if err := CheckName(name); err != nil {
			return Issued{}, err
		}
	}
	serverKeyID, err := p.serverKeyID(ctx, mode)
	if err != nil {
		return Issued{}, err
	}
	id, err := p.random(codeIDSize)
	if err != nil {
		return Issued{}, fmt.Errorf("make the identifier of a pairing code: %w", err)
	}
	secret, err := p.random(SecretSize)
	if err != nil {
		return Issued{}, fmt.Errorf("make the secret of a pairing code: %w", err)
	}
	now := p.now()
	code := Code{
		ID:         base64.RawURLEncoding.EncodeToString(id),
		SecretHash: sha256.Sum256(secret),
		CreatedAt:  now,
		ExpiresAt:  now.Add(CodeLifetime),
	}
	text, err := EncodeCode(&rememberv1.PairingCode{
		Address:     p.opts.Network.PublicURL,
		Mode:        mode,
		ServerKeyId: serverKeyID,
		CodeId:      code.ID,
		Secret:      secret,
	})
	if err != nil {
		return Issued{}, err
	}
	var target Person
	var made bool
	err = p.repos.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		// The codes no longer pending serve nobody: each new one sweeps them.
		if err := p.repos.Codes(tx).Prune(ctx, now); err != nil {
			return err
		}
		var err error
		if target, made, err = p.target(ctx, tx, name, now); err != nil {
			return err
		}
		code.PersonID = target.ID
		return p.repos.Codes(tx).Add(ctx, code)
	})
	if err != nil {
		return Issued{}, fmt.Errorf("make a pairing code: %w", err)
	}
	if made {
		p.log.Info().Int64("person_id", target.ID).Msg("made a person")
	}
	p.log.Info().Int64("person_id", target.ID).Time("expires_at", code.ExpiresAt).Msg("made a pairing code")
	return Issued{Text: text, ExpiresAt: code.ExpiresAt, Person: target}, nil
}

func (p *people) PairingPending(ctx context.Context) (bool, error) {
	var pending bool
	err := p.repos.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		pending, err = p.repos.Codes(tx).Pending(ctx, p.now())
		return err
	})
	if err != nil {
		return false, fmt.Errorf("tell whether a pairing code is pending: %w", err)
	}
	return pending, nil
}

// target returns the person a code made for name pairs a machine for: the owner for an empty
// name, else the person who goes by name, made at now when nobody does, which it tells.
func (p *people) target(ctx context.Context, tx store.Tx, name string, now time.Time) (Person, bool, error) {
	people := p.repos.People(tx)
	if name == "" {
		own, err := p.repos.Machines(tx).Own(ctx)
		if errors.Is(err, ErrMachineNotFound) {
			return Person{}, false, ErrNoOwner
		}
		if err != nil {
			return Person{}, false, err
		}
		owner, err := people.Get(ctx, own.PersonID)
		return owner, false, err
	}
	found, err := people.ByName(ctx, name)
	if !errors.Is(err, ErrPersonNotFound) {
		return found, false, err
	}
	made, err := people.Add(ctx, name, now)
	return made, err == nil, err
}

// serverKeyID returns the key id of the key of the server a code of mode pins: in mtls alone, where
// the machine reaches the server itself; behind Cloudflare, the certificate is Cloudflare's.
func (p *people) serverKeyID(ctx context.Context, mode rememberv1.NetworkMode) (string, error) {
	if mode != rememberv1.NetworkMode_NETWORK_MODE_MTLS {
		return "", nil
	}
	if p.opts.ServerKey == nil {
		return "", errors.New("read the key of the server: the server has none in mtls")
	}
	der, err := p.opts.ServerKey.PublicKey(ctx)
	if err != nil {
		return "", fmt.Errorf("read the key of the server: %w", err)
	}
	return transport.FingerprintOf(der).String(), nil
}

// codeMode is the mode a pairing code carries for the network mode of the configuration:
// unspecified while the network is off.
func codeMode(mode config.NetworkMode) rememberv1.NetworkMode {
	switch mode {
	case config.NetworkMTLS:
		return rememberv1.NetworkMode_NETWORK_MODE_MTLS
	case config.NetworkCloudflare:
		return rememberv1.NetworkMode_NETWORK_MODE_CLOUDFLARE
	case config.NetworkOff:
		return rememberv1.NetworkMode_NETWORK_MODE_UNSPECIFIED
	}
	return rememberv1.NetworkMode_NETWORK_MODE_UNSPECIFIED
}
