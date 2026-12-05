package admin

import (
	"context"
	"errors"

	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// getStatus answers how the server stands: whether its embedder is ready, why not and when it tries
// again, and how far the files it fetches stand, which its first start takes minutes to fetch. An
// embedder the server stops, as it restarts, is not ready, and no error: it gets ready again at the
// next start.
func (a *admin) getStatus(context.Context, transport.Identity, *rememberv1.GetStatusRequest) (*rememberv1.GetStatusResponse, error) {
	state := a.embedder.State()
	status := &rememberv1.EmbedderStatus{Model: a.embedder.Model(), Ready: state.Ready}
	if state.Err != nil && !errors.Is(state.Err, embedding.ErrNotReady) {
		status.Error = state.Err.Error()
	}
	status.RetryAt = convert.Timestamp(state.Retry)
	for _, p := range a.fetches.Running() {
		status.Downloads = append(status.Downloads, &rememberv1.Download{Path: p.Path, DoneBytes: p.Done, TotalBytes: p.Total})
	}
	return &rememberv1.GetStatusResponse{Embedder: status}, nil
}
