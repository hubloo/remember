package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// maxRecap bounds what is read of a recap kept: the server builds one of 8 KB of lines, and a few
// more of its fixed block.
const maxRecap = 1 << 20

// keptRecap is a recap as the folder of the recaps keeps it.
type keptRecap struct {
	Text    string    `json:"text"`
	BuiltAt time.Time `json:"built_at"`
}

// sessionStart prints the recap of the project of the session, forgets the states of the sessions
// left for a week, then sends the queues the sessions of the machine left in what the budget of the
// recap left: the session never waits for them longer than it would for a server late with the
// recap.
func (h *Hooks) sessionStart(ctx context.Context, r *run, out io.Writer) error {
	p := h.project(ctx, r)
	text, answered := h.recap(ctx, r, p)
	if err := h.agent.Answer(ctx, out, r.event, text); err != nil {
		return fmt.Errorf("answer the recap: %w", err)
	}
	forgot, err := h.sweepStates(ctx, r.event.SessionID)
	if err != nil {
		r.warn(err, "forget the old states")
	}
	if forgot > 0 {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Int("forgot", forgot) })
	}
	if !answered {
		return nil
	}
	send, cancel := context.WithDeadline(ctx, r.start.Add(h.budgets.Recap))
	defer cancel()
	h.send(send, r, r.event.SessionID)
	return nil
}

// recap returns the recap of p and whether the server answered it: the server's within the budget
// of the recap, which the folder of the recaps keeps for the next time, else the one it kept, with
// its age; nothing when it kept none.
func (h *Hooks) recap(ctx context.Context, r *run, p project.Project) (string, bool) {
	call, cancel := context.WithDeadline(ctx, r.start.Add(h.budgets.Recap))
	defer cancel()
	answer, err := h.server.GetRecap(call, &rememberv1.GetRecapRequest{Project: refOf(p)})
	if err == nil {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "server") })
		built := h.now()
		if answer.GetBuiltAt().IsValid() {
			built = answer.GetBuiltAt().AsTime()
		}
		if err := h.keepRecap(p, keptRecap{Text: answer.GetText(), BuiltAt: built}); err != nil {
			r.warn(err, "keep the recap")
		}
		return answer.GetText(), true
	}
	r.warn(err, "get the recap")
	kept, ok, err := h.keptRecap(p)
	if err != nil {
		r.warn(err, "read the recap kept")
	}
	if !ok {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "none") })
		return "", false
	}
	since := h.now().Sub(kept.BuiltAt)
	r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "kept").Dur("age", since) })
	return withAge(kept.Text, since), false
}

// recapPath is the file of the recap of p: named after a hash of its key, which holds slashes and
// colons no file name takes.
func (h *Hooks) recapPath(p project.Project) string {
	sum := sha256.Sum256([]byte(p.Key))
	return filepath.Join(h.recaps, hex.EncodeToString(sum[:16])+".json")
}

// keepRecap keeps the recap of p for when the server does not answer.
func (h *Hooks) keepRecap(p project.Project, recap keptRecap) error {
	data, err := json.Marshal(recap)
	if err != nil {
		return fmt.Errorf("write the recap: %w", err)
	}
	return writePrivate(h.recapPath(p), data)
}

// keptRecap returns the recap kept for p, and whether there is one.
func (h *Hooks) keptRecap(p project.Project) (keptRecap, bool, error) {
	data, err := readLimited(h.recapPath(p), maxRecap)
	if err != nil {
		return keptRecap{}, false, ignoreMissing(err)
	}
	var recap keptRecap
	if err := json.Unmarshal(data, &recap); err != nil {
		return keptRecap{}, false, fmt.Errorf("read the recap kept: %w", err)
	}
	return recap, recap.Text != "", nil
}

// withAge says, under the heading of a recap kept, how old it is and why the agent reads it.
func withAge(text string, since time.Duration) string {
	note := fmt.Sprintf("_Cached %s ago: the memory server did not answer in time._", age(since))
	heading, rest, ok := strings.Cut(text, "\n")
	if !ok || !strings.HasPrefix(heading, "# ") {
		return note + "\n\n" + text
	}
	return heading + "\n" + note + "\n" + rest
}

// age reads a duration as a person says it: "less than a minute", "12 min", "3 h", "4 days".
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
}
