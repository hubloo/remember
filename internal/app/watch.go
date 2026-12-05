package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/kit/cli"
)

// ErrEmbedderBroken is returned by install when the embedder of the server can never get ready.
var ErrEmbedderBroken = errors.New("EMBEDDER_BROKEN")

const (
	// statusPoll is how often install asks the server how it stands while its embedder gets ready.
	statusPoll = time.Second
	// statusTimeout bounds one question to the server.
	statusTimeout = 10 * time.Second
	// unreachablePolls is how many polls the watch waits for a server it cannot reach, as one that
	// restarts, before it gives up: a minute at the poll of install.
	unreachablePolls = 60
)

// watchEmbedder asks admin how the server stands until its embedder is ready, and writes to out
// how far the files it fetches stand, each at every tenth. The embedder gets ready in the server,
// whether anyone watches or not: when ctx ends, such as on Ctrl-C, the watch stops and says so,
// and the server goes on. A server it cannot reach, as one that restarts, it asks again for
// unreachablePolls polls. An embedder that can never get ready ends the watch with
// ErrEmbedderBroken.
func watchEmbedder(ctx context.Context, admin client.Admin, poll time.Duration, out io.Writer) error {
	w := watch{out: out, steps: map[string]int64{}}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	var unreachable time.Time
	for {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		status, err := admin.GetStatus(askCtx, &rememberv1.GetStatusRequest{})
		cancel()
		switch {
		case ctx.Err() != nil:
			return w.stop()
		case errors.Is(err, client.ErrUnreachable) && unreachable.IsZero():
			unreachable = time.Now()
		case errors.Is(err, client.ErrUnreachable) && time.Since(unreachable) < unreachablePolls*poll:
		case err != nil:
			return fmt.Errorf("ask the server how it stands: %w", err)
		default:
			unreachable = time.Time{}
			if done, err := w.show(status.GetEmbedder()); done || err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return w.stop()
		case <-ticker.C:
		}
	}
}

// watch is what a watch of the embedder wrote so far.
type watch struct {
	out     io.Writer
	started bool
	// fetching tells whether the watch said the server fetches the files of the model.
	fetching bool
	// steps is the last tenth written of each file.
	steps map[string]int64
	err   string
}

// show writes what changed in e, and tells whether the watch is over.
func (w *watch) show(e *rememberv1.EmbedderStatus) (bool, error) {
	if e.GetReady() {
		w.say("The embedding model %s is ready.\n", e.GetModel())
		return true, nil
	}
	if !w.started {
		w.started = true
		w.say("Loading the embedding model %s: Ctrl-C stops watching, not the server.\n", e.GetModel())
	}
	if len(e.GetDownloads()) > 0 && !w.fetching {
		w.fetching = true
		w.say("Fetching its files once, with its runtime:\n")
	}
	for _, d := range e.GetDownloads() {
		step := int64(0)
		if d.GetTotalBytes() > 0 {
			step = d.GetDoneBytes() * 10 / d.GetTotalBytes()
		}
		if last, ok := w.steps[d.GetPath()]; ok && step <= last {
			continue
		}
		w.steps[d.GetPath()] = step
		w.say("  %s: %d %% of %s\n", d.GetPath(), step*10, size(d.GetTotalBytes()))
	}
	if e.GetError() == "" || e.GetError() == w.err {
		return false, nil
	}
	w.err = e.GetError()
	if e.GetRetryAt() == nil {
		return true, &cli.ExitError{Code: cli.ExitFailed, Err: fmt.Errorf(
			"the embedding model cannot get ready, the search uses the words alone: %s: %w", w.err, ErrEmbedderBroken)}
	}
	w.say("The embedding model is not ready: %s; the server tries again at %s.\n",
		w.err, e.GetRetryAt().AsTime().Local().Format(time.TimeOnly))
	return false, nil
}

// stop ends a watch its caller stopped, the server going on.
func (w *watch) stop() error {
	w.say("The server goes on in the background: remember doctor tells when it is ready.\n")
	return nil
}

func (w *watch) say(format string, args ...any) {
	_, _ = fmt.Fprintf(w.out, format, args...)
}

// size writes n bytes in megabytes, or gigabytes past one.
func size(n int64) string {
	if n >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(n)/1e6)
}
