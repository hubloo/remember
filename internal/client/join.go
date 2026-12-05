package client

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/keystore"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// Join pairs this machine with the server of a pairing code, for the person the code was made
// for, under the name machine, such as its host name. It reaches the address of the code in mutual
// TLS, presenting the certificate of keys, the key of the machine made on first use, and sends
// the code only to a server that holds the key the code pins. Once the server accepts the key of
// the machine, it keeps the pairing in the folder of the client of home, in place of any other,
// and returns it: every Client made from then on reaches that server.
//
// A code the server refuses, or a server that lets no machine join, fails with ErrPairingRefused;
// a code in a mode other than mtls with ErrUnsupportedMode, before anything is sent. The deadline
// is the one of ctx. An error never quotes the code.
func Join(ctx context.Context, home config.Home, keys keystore.KeyStore, code, machine string, opts ...Option) (Pairing, error) {
	parsed, err := ParseCode(code)
	if err != nil {
		return Pairing{}, err
	}
	if parsed.GetMode() != rememberv1.NetworkMode_NETWORK_MODE_MTLS {
		return Pairing{}, fmt.Errorf("%w: the code is for a server reached through %s, and this remember joins over %s alone",
			ErrUnsupportedMode, modeName(parsed.GetMode()), config.NetworkMTLS)
	}
	// ParseCode checked the pin of a code in mtls.
	pin, _ := transport.ParseFingerprint(parsed.GetServerKeyId())
	if err := home.Ensure(); err != nil {
		return Pairing{}, err
	}
	public, err := keys.PublicKey(ctx)
	if err != nil {
		return Pairing{}, fmt.Errorf("read the key of this machine: %w", err)
	}
	c := paired(parsed.GetAddress(), pin, keys, optionsOf(opts))
	defer c.http.CloseIdleConnections()
	joined := &rememberv1.JoinResponse{}
	err = c.send(ctx, joinRoute, joinRoute.pattern, nil, &rememberv1.JoinRequest{
		CodeId:      parsed.GetCodeId(),
		Secret:      parsed.GetSecret(),
		MachineName: machine,
		PublicKey:   public,
	}, joined)
	if errors.Is(err, ErrUnauthenticated) {
		// The server lets a machine it does not know in only while a pairing code is pending.
		return Pairing{}, fmt.Errorf("%w: %w", ErrPairingRefused, err)
	}
	if err != nil {
		return Pairing{}, err
	}
	p := Pairing{
		Server:    parsed.GetAddress(),
		Mode:      config.NetworkMTLS,
		ServerKey: pin,
		Machine:   Machine{ID: joined.GetMachine().GetId(), Name: joined.GetMachine().GetName()},
		Person:    Person{ID: joined.GetPerson().GetId(), Name: joined.GetPerson().GetName()},
	}
	if at := joined.GetMachine().GetJoinedAt(); at != nil {
		p.JoinedAt = at.AsTime()
	}
	if p.Machine.ID == 0 || p.Person.ID == 0 {
		return Pairing{}, fmt.Errorf("%s: %w: a join that names no machine or no person", joinRoute, ErrUnexpectedAnswer)
	}
	if err := WritePairing(home.ClientDir(), p); err != nil {
		return Pairing{}, fmt.Errorf("keep the pairing: %w", err)
	}
	return p, nil
}

// modeName is a network mode as the configuration names it, cloudflare, or the number of a mode
// from a newer server.
func modeName(mode rememberv1.NetworkMode) string {
	return strings.ToLower(strings.TrimPrefix(mode.String(), "NETWORK_MODE_"))
}
