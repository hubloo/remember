// Package pairing serves PairingService (proto/remember/v1/pairing.proto): the join of a machine
// with a pairing code, served on the network alone, to the machines joining.
package pairing

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// pairing serves PairingService.
type pairing struct {
	pairing person.Pairing
}

// routes returns the route of PairingService.
func routes(p person.Pairing) []api.Route {
	s := &pairing{pairing: p}
	return []api.Route{api.Handle(http.MethodPost, "/v1/join", s.join)}
}

// join pairs the machine with the key its transport proved it holds, which must be the key it
// registers: the API serves the join to the machines joining alone, each with the key it proved.
func (s *pairing) join(ctx context.Context, id transport.Identity, req *rememberv1.JoinRequest) (*rememberv1.JoinResponse, error) {
	joined, err := s.pairing.Join(ctx, person.JoinRequest{
		CodeID:      req.GetCodeId(),
		Secret:      req.GetSecret(),
		MachineName: req.GetMachineName(),
		PublicKey:   req.GetPublicKey(),
		ProvedKey:   id.Key,
	})
	if errors.Is(err, person.ErrKeyRegistered) {
		// The one refusal the answer tells apart, to the holder of the right secret alone: the
		// machine joins again with a new key.
		return nil, fmt.Errorf("%w: the public key is registered already, or was removed: join again with a new key",
			person.ErrPairingRefused)
	}
	if err != nil {
		return nil, err
	}
	return &rememberv1.JoinResponse{Person: convert.Person(joined.Person), Machine: convert.Machine(joined.Machine)}, nil
}
