package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The bounds of the answer of a recall the state of a session keeps: the items the agent reads,
// the bytes of each of their texts, and the bytes of the answer as the state writes it, which
// escapes some characters in six, so that a state that holds three stays under maxState.
const (
	maxKeptItems  = 5
	maxKeptText   = 1 << 10
	maxKeptAnswer = 16 << 10
)

// watch asks the server where the recall of turn stands until it is no longer pending, Poll
// apart, and keeps its answer in the state of the session, for an action to deliver with no call
// of its own. It stops once the state no longer holds the recall without an answer: an action
// delivered it or let it go, or the session ended. A question the server leaves without an answer
// is asked again until the budget of the hook ends; one the server fails at, until it failed
// maxMisses times; any other error the server answers is no recall.
func (h *Hooks) watch(ctx context.Context, r *run, turn int) {
	req := &rememberv1.GetRecallRequest{SessionId: r.event.SessionID, TurnIndex: index(turn)}
	polled, failures := 0, 0
	var missed error
	defer func() {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Int("polled", polled) })
		if missed != nil {
			r.warn(missed, "watch the recall")
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(h.budgets.Poll):
		}
		if !h.awaits(r, turn) {
			return
		}
		call, cancel := context.WithTimeout(ctx, h.budgets.Async)
		answer, err := h.server.GetRecall(call, req)
		cancel()
		polled++
		missed = nil
		if err != nil && unanswered(err) {
			if failed(err) {
				failures++
			}
			if failures < maxMisses {
				missed = err
				continue
			}
		}
		switch {
		case err == nil && answer.GetState() == rememberv1.RecallState_RECALL_STATE_PENDING:
			continue
		case err != nil:
			if !errors.Is(err, client.ErrNotFound) {
				r.warn(err, "get the recall")
			}
			answer = &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_FAILED}
		}
		r.note(func(c zerolog.Context) zerolog.Context { return c.Str("settled", stateName(answer.GetState())) })
		if err := h.keepAnswer(ctx, r.event.SessionID, turn, answer); err != nil {
			r.warn(err, "keep the answer of the recall")
		}
		return
	}
}

// unanswered says whether a question failed for want of an answer of the server, which a later
// question may get: nothing reached the server, nothing came back, or the server failed at it.
func unanswered(err error) bool {
	if failed(err) {
		return true
	}
	if _, answered := errors.AsType[*client.Error](err); answered {
		return false
	}
	for _, final := range []error{client.ErrNotFound, client.ErrIncompatibleAPI, client.ErrUnauthenticated, client.ErrUnexpectedAnswer} {
		if errors.Is(err, final) {
			return false
		}
	}
	return true
}

// failed says whether the server answered err for a failure of its own, such as one of a server
// that restarts, rather than for the question.
func failed(err error) bool {
	if errors.Is(err, client.ErrInternal) || errors.Is(err, client.ErrUnavailable) {
		return true
	}
	e, ok := errors.AsType[*client.Error](err)
	return ok && e.Status >= http.StatusInternalServerError
}

// awaits says whether the state of the session of r holds the recall of turn without an answer.
func (h *Hooks) awaits(r *run, turn int) bool {
	s, err := h.readState(r.event.SessionID)
	if err != nil {
		r.warn(err, "read the state")
		return false
	}
	return slices.ContainsFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn == turn && len(p.Answer) == 0 })
}

// keepAnswer keeps in the state of session the answer of the recall of turn, bound, unless the
// state no longer holds the recall, or holds its answer already.
func (h *Hooks) keepAnswer(ctx context.Context, session string, turn int, answer *rememberv1.GetRecallResponse) error {
	data, err := keptAnswer(answer)
	if err != nil {
		return err
	}
	return h.updateState(ctx, session, func(s *state) bool {
		i := slices.IndexFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn == turn })
		if i < 0 || len(s.Recalls[i].Answer) > 0 {
			return false
		}
		s.Recalls[i].Answer = data
		return true
	})
}

// keptAnswer returns answer as a state writes it: its first maxKeptItems items, each of their texts
// cut to maxKeptText bytes, and as many of them as the answer holds in maxKeptAnswer bytes.
func keptAnswer(answer *rememberv1.GetRecallResponse) (json.RawMessage, error) {
	kept, ok := proto.Clone(answer).(*rememberv1.GetRecallResponse)
	if !ok {
		kept = &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_FAILED}
	}
	kept.Items = kept.GetItems()[:min(len(kept.GetItems()), maxKeptItems)]
	for _, item := range kept.GetItems() {
		item.FirstLine, item.Takeaway = clip(item.GetFirstLine()), clip(item.GetTakeaway())
	}
	for {
		data, err := protojson.Marshal(kept)
		if err != nil {
			return nil, fmt.Errorf("write the answer of the recall: %w", err)
		}
		// The bytes the state writes, its characters escaped as it escapes them.
		written, err := json.Marshal(json.RawMessage(data))
		if err != nil {
			return nil, fmt.Errorf("write the answer of the recall: %w", err)
		}
		if len(written) <= maxKeptAnswer || len(kept.GetItems()) == 0 {
			return written, nil
		}
		kept.Items = kept.GetItems()[:len(kept.GetItems())-1]
	}
}

// clip cuts s to maxKeptText bytes, a character cut in two dropped.
func clip(s string) string {
	if len(s) <= maxKeptText {
		return s
	}
	return strings.ToValidUTF8(s[:maxKeptText], "")
}

// ForgetRecord strikes the record id out of the answers of the recalls the states of the sessions
// of home keep, under the lock of their folder, so that no action of this machine delivers a
// record forgotten from it. An answer left without an item is an empty one.
func ForgetRecord(ctx context.Context, home config.Home, id uint64) error {
	h := &Hooks{sessions: filepath.Join(home.ClientDir(), sessionsFolder)}
	entries, err := os.ReadDir(h.sessions)
	if err != nil {
		return ignoreMissing(err)
	}
	unlock, err := lock(ctx, filepath.Join(h.sessions, lockFile))
	if err != nil {
		return err
	}
	defer unlock()
	var errs []error
	for _, e := range entries {
		session, ok := strings.CutSuffix(e.Name(), ".json")
		if !e.Type().IsRegular() || !ok || capture.CheckSession(session) != nil {
			continue
		}
		err := h.changeState(session, func(s *state) bool {
			changed := false
			for i, p := range s.Recalls {
				answer, held, err := strike(p, id)
				errs = append(errs, err)
				if held && err == nil {
					s.Recalls[i].Answer, changed = answer, true
				}
			}
			return changed
		})
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("forget the record in the recalls of the sessions: %w", err)
	}
	return nil
}

// strike returns the answer p keeps without the record id, and whether it held it.
func strike(p pendingRecall, id uint64) (json.RawMessage, bool, error) {
	if len(p.Answer) == 0 {
		return nil, false, nil
	}
	answer := answerOf(p)
	items := len(answer.GetItems())
	answer.Items = slices.DeleteFunc(answer.GetItems(), func(item *rememberv1.RecallItem) bool { return item.GetId() == id })
	if len(answer.GetItems()) == items {
		return nil, false, nil
	}
	if len(answer.GetItems()) == 0 {
		answer.State = rememberv1.RecallState_RECALL_STATE_EMPTY
	}
	data, err := keptAnswer(answer)
	return data, true, err
}

// answerOf returns the answer a state keeps for a recall, a failed one when it does not read.
func answerOf(p pendingRecall) *rememberv1.GetRecallResponse {
	answer := &rememberv1.GetRecallResponse{}
	if err := protojson.Unmarshal(p.Answer, answer); err != nil {
		return &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_FAILED}
	}
	return answer
}

// stateName is the name of the state of a recall in the log of the hooks.
func stateName(s rememberv1.RecallState) string {
	return strings.ToLower(strings.TrimPrefix(s.String(), "RECALL_STATE_"))
}
