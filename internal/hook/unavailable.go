package hook

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// unavailable is the server of a machine whose client could not be made, such as one whose pairing
// does not read: nothing reaches it, and the hooks go on with what the machine keeps. It answers
// the routes of the hooks alone.
type unavailable struct {
	client.Client
	err error
}

func (u unavailable) fail() error {
	return fmt.Errorf("%w: %w", client.ErrUnreachable, u.err)
}

func (u unavailable) GetRecap(context.Context, *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error) {
	return nil, u.fail()
}

func (u unavailable) StartRecall(context.Context, *rememberv1.StartRecallRequest) (*rememberv1.StartRecallResponse, error) {
	return nil, u.fail()
}

func (u unavailable) GetRecall(context.Context, *rememberv1.GetRecallRequest) (*rememberv1.GetRecallResponse, error) {
	return nil, u.fail()
}

func (u unavailable) SubmitTurns(context.Context, *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error) {
	return nil, u.fail()
}

func (u unavailable) EndSession(context.Context, *rememberv1.EndSessionRequest) (*rememberv1.EndSessionResponse, error) {
	return nil, u.fail()
}
