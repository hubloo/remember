package hook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// errBuiltBefore is returned for a recap the server began to build before the one kept, which
// stays.
var errBuiltBefore = errors.New("BUILT_BEFORE_KEPT")

// keptRecap is a recap as the folder of the recaps keeps it: when the server began to build it,
// and when the machine received it, on its own clock.
type keptRecap struct {
	Text    string    `json:"text"`
	BuiltAt time.Time `json:"built_at"`
	KeptAt  time.Time `json:"kept_at"`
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
	answer, err := h.getRecap(call, p)
	if err == nil {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "server") })
		if err := h.keepRecap(call, p, answer); err != nil {
			r.warn(err, "keep the recap")
		}
		return answer.Text, true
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
	since := h.age(kept)
	r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "kept").Dur("age", since) })
	return withAge(kept.Text, since), false
}

// refreshRecap asks the server for the recap of p within the budget of the recap, and keeps it: the
// next session of the project starts with a recap no older than the last turn that reached the
// server, even when the server does not answer its start in time. A recap the server does not
// answer leaves the one kept as it was.
func (h *Hooks) refreshRecap(ctx context.Context, r *run, p project.Project) {
	call, cancel := context.WithTimeout(ctx, h.budgets.Recap)
	defer cancel()
	answer, err := h.getRecap(call, p)
	if err != nil {
		r.warn(err, "refresh the recap")
		return
	}
	if err := h.keepRecap(ctx, p, answer); err != nil {
		r.warn(err, "keep the recap")
		return
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Str("recap", "refreshed") })
}

// getRecap returns the recap of p as the server answers it, to keep: stamped when the server began
// to build it, or when it arrived for a server that does not say.
func (h *Hooks) getRecap(ctx context.Context, p project.Project) (keptRecap, error) {
	answer, err := h.server.GetRecap(ctx, &rememberv1.GetRecapRequest{Project: refOf(p)})
	if err != nil {
		return keptRecap{}, err
	}
	arrived := h.now()
	built := arrived
	if answer.GetBuiltAt().IsValid() {
		built = answer.GetBuiltAt().AsTime()
	}
	return keptRecap{Text: answer.GetText(), BuiltAt: built, KeptAt: arrived}, nil
}

// age returns how old recap is, as the machine can tell: since the server built it, or since the
// machine kept it when the clock of the server put the build later; never less than nothing.
func (h *Hooks) age(recap keptRecap) time.Duration {
	at := recap.BuiltAt
	if !recap.KeptAt.IsZero() && recap.KeptAt.Before(at) {
		at = recap.KeptAt
	}
	return max(h.now().Sub(at), 0)
}

// recapPath is the file of the recap of p: named after a hash of its key, which holds slashes and
// colons no file name takes.
func (h *Hooks) recapPath(p project.Project) string {
	sum := sha256.Sum256([]byte(p.Key))
	return filepath.Join(h.recaps, hex.EncodeToString(sum[:16])+".json")
}

// keepRecap keeps recap, the server's answer for p, whole in place of the one kept: an empty one
// too, so that a record forgotten since never outlives it in the folder. The hooks of the sessions
// of a project keep its recap side by side, under the lock of the folder: an answer the server
// began to build before the one kept, as a hook slower than another may receive it, may hold a
// record forgotten since, and leaves it in place (errBuiltBefore). One built earlier by a whole
// budget of a hook or more, which no hook holds an answer for, comes from a clock set back, and
// takes its place: the recap kept never stays frozen on a clock that ran ahead.
func (h *Hooks) keepRecap(ctx context.Context, p project.Project, recap keptRecap) error {
	data, err := json.Marshal(recap)
	if err != nil {
		return fmt.Errorf("write the recap: %w", err)
	}
	if err := makePrivateDir(h.recaps); err != nil {
		return err
	}
	unlock, err := lock(ctx, filepath.Join(h.recaps, lockFile))
	if err != nil {
		return err
	}
	defer unlock()
	kept, err := h.readRecap(h.recapPath(p))
	if ahead := kept.BuiltAt.Sub(recap.BuiltAt); err == nil && ahead > 0 && ahead < h.budgets.Hook {
		return errBuiltBefore
	}
	return writePrivate(h.recapPath(p), data)
}

// keptRecap returns the recap kept for p, and whether there is one.
func (h *Hooks) keptRecap(p project.Project) (keptRecap, bool, error) {
	recap, err := h.readRecap(h.recapPath(p))
	if err != nil {
		return keptRecap{}, false, err
	}
	return recap, recap.Text != "", nil
}

// readRecap returns the recap kept at path, an empty one included; a zero one when none is kept.
func (h *Hooks) readRecap(path string) (keptRecap, error) {
	data, err := readLimited(path, maxRecap)
	if err != nil {
		return keptRecap{}, ignoreMissing(err)
	}
	var recap keptRecap
	if err := json.Unmarshal(data, &recap); err != nil {
		return keptRecap{}, fmt.Errorf("read the recap kept: %w", err)
	}
	return recap, nil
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
