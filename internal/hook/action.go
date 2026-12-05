package hook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/client"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// errPanicked is the error of a question of a recall that panicked.
var errPanicked = errors.New("PANICKED")

// maxMisses is how many questions of a recall of the current turn the server may leave without an
// answer before the turn goes without it: each costs the agent the budget of a recall.
const maxMisses = 3

// delivery is a recall ready to give the agent: its items, and whether it is that of the turn
// before.
type delivery struct {
	items    []*rememberv1.RecallItem
	previous bool
}

// asked is the answer to the question whether a recall is ready.
type asked struct {
	recall pendingRecall
	answer *rememberv1.GetRecallResponse
	err    error
}

// action asks the server for the recalls the state of the session holds, and gives the agent those
// that are ready, once: a recall is delivered once its state no longer holds it, and only by the
// hook that took it out. The recall of the turn before is asked once more, at the first action of
// this one; the recall of this turn, until it is no longer pending.
func (h *Hooks) action(ctx context.Context, r *run, out io.Writer) error {
	s, err := h.readState(r.event.SessionID)
	if err != nil {
		return err
	}
	if len(s.Recalls) == 0 {
		return nil
	}
	answers := h.ask(ctx, r.event.SessionID, s.Recalls)
	var ready []delivery
	err = h.updateState(ctx, r.event.SessionID, func(s *state) bool {
		ready = nil
		for _, a := range answers {
			i := slices.IndexFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn == a.recall.Turn })
			if i < 0 {
				continue
			}
			past := a.recall.Turn < s.Turn
			switch {
			case a.err != nil && !errors.Is(a.err, client.ErrNotFound):
				r.warn(a.err, "get the recall")
				s.Recalls[i].Misses++
				if !past && s.Recalls[i].Misses < maxMisses {
					continue
				}
			case a.answer.GetState() == rememberv1.RecallState_RECALL_STATE_READY:
				ready = append(ready, delivery{items: a.answer.GetItems(), previous: past})
				s.Delivered = max(s.Delivered, a.recall.Turn)
			case a.answer.GetState() == rememberv1.RecallState_RECALL_STATE_PENDING && !past:
				continue
			}
			s.Recalls = slices.Delete(s.Recalls, i, i+1)
		}
		return true
	})
	if err != nil {
		return err
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Int("asked", len(answers)).Int("ready", len(ready)) })
	if err := h.agent.Answer(ctx, out, r.event, recallBlock(ready, h.now)); err != nil {
		return fmt.Errorf("answer the recall: %w", err)
	}
	return nil
}

// ask asks the server where each recall stands, all at once, each within the budget of a recall. A
// question that panics fails alone: a panic out of Run's goroutine would end the process, which the
// agent reads as a hook that failed.
func (h *Hooks) ask(ctx context.Context, session string, recalls []pendingRecall) []asked {
	answers := make([]asked, len(recalls))
	var wg sync.WaitGroup
	for i, p := range recalls {
		wg.Go(func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					answers[i] = asked{recall: p, err: fmt.Errorf("%w: %v", errPanicked, recovered)}
				}
			}()
			call, cancel := context.WithTimeout(ctx, h.budgets.Recall)
			defer cancel()
			answer, err := h.server.GetRecall(call, &rememberv1.GetRecallRequest{SessionId: session, TurnIndex: index(p.Turn)})
			answers[i] = asked{recall: p, answer: answer, err: err}
		})
	}
	wg.Wait()
	return answers
}

// kinds name the kinds of records as a line of the recall says them.
var kinds = map[rememberv1.Kind]string{
	rememberv1.Kind_KIND_JOURNAL_ENTRY:   "journal",
	rememberv1.Kind_KIND_SESSION_SUMMARY: "summary",
	rememberv1.Kind_KIND_THREAD:          "thread",
	rememberv1.Kind_KIND_FACT:            "fact",
}

// recallBlock writes the recalls ready for the agent, one line per item: its id, its kind and its
// day, its first line, then its takeaway. The recall of the turn before says so; an item two
// recalls hold is written once.
func recallBlock(ready []delivery, now func() time.Time) string {
	var blocks []string
	seen := map[uint64]bool{}
	for _, d := range ready {
		var lines []string
		for _, item := range d.items {
			if seen[item.GetId()] {
				continue
			}
			seen[item.GetId()] = true
			lines = append(lines, itemLine(item, now))
		}
		if len(lines) == 0 {
			continue
		}
		heading := "Memory for this message:"
		if d.previous {
			heading = "Memory for the previous message:"
		}
		blocks = append(blocks, heading+"\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(blocks, "\n\n")
}

// itemLine reads "- #91002 (journal · 3 Dec) Commitlint scopes are discovered… → Use the existing
// commitlint config.", leaving out what the item does not say. The day of an item of another year
// than this one says its year.
func itemLine(item *rememberv1.RecallItem, now func() time.Time) string {
	var about []string
	if kind := kinds[item.GetKind()]; kind != "" {
		about = append(about, kind)
	}
	if item.GetCreatedAt().IsValid() {
		today := now()
		day := item.GetCreatedAt().AsTime().In(today.Location())
		layout := "2 Jan"
		if day.Year() != today.Year() {
			layout = "2 Jan 2006"
		}
		about = append(about, day.Format(layout))
	}
	line := "- #" + strconv.FormatUint(item.GetId(), 10)
	if len(about) > 0 {
		line += " (" + strings.Join(about, " · ") + ")"
	}
	if first := oneLine(item.GetFirstLine()); first != "" {
		line += " " + first
	}
	if takeaway := oneLine(item.GetTakeaway()); takeaway != "" {
		line += " → " + takeaway
	}
	return line
}

// oneLine keeps a text of the memory to one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
