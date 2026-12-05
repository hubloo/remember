package hook

import (
	"context"
	"fmt"
	"io"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// sessionStart prints the recap of the project of the session.
func (h *Hooks) sessionStart(ctx context.Context, r *run, out io.Writer) error {
	text := h.recap(ctx, r, h.project(ctx, r))
	if err := h.agent.Answer(ctx, out, r.event, text); err != nil {
		return fmt.Errorf("answer the recap: %w", err)
	}
	return nil
}

// recap returns the recap of p the server answers within the budget of the recap; nothing when it
// does not: the session does not wait for it.
func (h *Hooks) recap(ctx context.Context, r *run, p project.Project) string {
	call, cancel := context.WithDeadline(ctx, r.start.Add(h.budgets.Recap))
	defer cancel()
	answer, err := h.server.GetRecap(call, &rememberv1.GetRecapRequest{Project: refOf(p)})
	if err != nil {
		r.warn(err, "get the recap")
		r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "none") })
		return ""
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "server") })
	return answer.GetText()
}
