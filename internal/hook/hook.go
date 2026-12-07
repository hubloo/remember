// Package hook runs the hooks of an agent, `remember hook <moment>`: at each moment of a session,
// the agent starts the program, which does the work of the moment and exits. The start of a session
// prints the recap of its project; the message of the user starts its recall; the first actions of
// the agent deliver it; the end of a turn queues its trace, sends the queues and keeps the recap of
// the project for the next start; the end of the session tells the server. Nothing of Remember runs
// between two hooks: what one hook leaves for the next lives in the folder of the client.
//
// A hook never fails the agent: whatever goes wrong, it says nothing the agent would read as an
// instruction, and logs what went wrong, never what the session holds.
package hook

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/project"
)

// Parts are what the hooks work with.
type Parts struct {
	// Agent is the agent whose hooks run.
	Agent agent.Agent
	// Server is the server of the machine: the one it is paired with, or its own.
	Server client.Client
	// Queue keeps the turns of each session until the server confirms them.
	Queue capture.Queue
	// Filter removes the secrets of what leaves the machine.
	Filter capture.SecretFilter
	// Projects tells the project of the folder of a session.
	Projects project.Identifier
	// Home is the home folder of Remember, whose client folder keeps the recaps of the projects and
	// the state of the sessions.
	Home config.Home
	// UserHome is the home folder of the person, which holds no project.
	UserHome string
	// Budgets bound the time of each hook; a budget left zero takes its default.
	Budgets Budgets
	// Async says that the agent runs the hooks without waiting for them: those of the message and
	// of the end of a session then take the budget Async for each call, and that of the message
	// only starts its recall, the hook told Local keeping its turn.
	Async bool
	// Local says that the hook does the work of its moment on the machine alone: that of the
	// message keeps its turn, and leaves its recall to the hook told Async.
	Local bool
	// Watch says that the hook of a message told Async watches the recall it started until it is
	// ready, within the budget Watch: its handler gives it the time, which the handler of an
	// older setup does not.
	Watch bool
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	Log zerolog.Logger
}

// Hooks runs the hook of each moment of the sessions of an agent.
type Hooks struct {
	agent    agent.Agent
	server   client.Client
	queue    capture.Queue
	filter   capture.SecretFilter
	projects project.Identifier
	// recaps is the folder of the last recap of each project, sessions that of the state of each
	// session, forgotten the file of the tombstones of the records struck from the machine.
	recaps    string
	sessions  string
	forgotten string
	userHome  string
	budgets   Budgets
	async     bool
	local     bool
	watching  bool
	now       func() time.Time
	log       zerolog.Logger
}

// sessionsFolder is the folder of the client that keeps the state of each session.
const sessionsFolder = "sessions"

// New returns the hooks of parts.
func New(parts Parts) *Hooks {
	now := parts.Now
	if now == nil {
		now = time.Now
	}
	return &Hooks{
		agent:     parts.Agent,
		server:    parts.Server,
		queue:     parts.Queue,
		filter:    parts.Filter,
		projects:  parts.Projects,
		recaps:    parts.Home.Recaps(),
		sessions:  filepath.Join(parts.Home.ClientDir(), sessionsFolder),
		forgotten: filepath.Join(parts.Home.ClientDir(), forgottenFile),
		userHome:  parts.UserHome,
		budgets:   parts.Budgets.withDefaults(),
		async:     parts.Async,
		local:     parts.Local,
		watching:  parts.Async && parts.Watch,
		now:       now,
		log:       parts.Log,
	}
}

// run is one hook as it runs: its event, when it started, and the logger of its line.
type run struct {
	event agent.Event
	start time.Time
	log   *zerolog.Logger
}

// note adds fields to the line the hook logs as it ends.
func (r *run) note(fields func(zerolog.Context) zerolog.Context) {
	r.log.UpdateContext(fields)
}

// warn logs what went wrong in the work of the hook, which the hook goes on without.
func (r *run) warn(err error, what string) {
	r.log.Warn().Err(err).Msg(what)
}

// Run runs the hook of moment, the event of the agent on in, and writes the answer of the hook to
// out. It returns once the work of the moment is done or its budget is spent; nothing that goes
// wrong fails it.
func (h *Hooks) Run(ctx context.Context, moment agent.Moment, in io.Reader, out io.Writer) {
	start := time.Now()
	log := h.log.With().Str("moment", string(moment)).Logger()
	r := &run{start: start, log: &log}
	ctx, cancel := context.WithTimeout(ctx, h.budgets.of(moment, h.async, h.watching))
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error().Str("panic", fmt.Sprint(recovered)).Dur("took", time.Since(start)).Msg("hook failed")
		}
	}()
	err := h.run(ctx, r, moment, in, out)
	line := log.Info()
	if err != nil {
		line = log.Warn().Err(err)
	}
	line.Dur("took", time.Since(start)).Msg("hook")
}

// run parses the event of the moment and does its work.
func (h *Hooks) run(ctx context.Context, r *run, moment agent.Moment, in io.Reader, out io.Writer) error {
	work := h.work(moment)
	if work == nil {
		return fmt.Errorf("%w: %q", agent.ErrUnknownMoment, moment)
	}
	event, ok, err := h.agent.Parse(ctx, moment, in)
	if err != nil {
		return fmt.Errorf("read the event: %w", err)
	}
	if !ok {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Bool("skipped", true) })
		return nil
	}
	if err := capture.CheckSession(event.SessionID); err != nil {
		return fmt.Errorf("read the event: %w", err)
	}
	r.event = event
	r.note(func(c zerolog.Context) zerolog.Context { return c.Str("session", event.SessionID) })
	return work(ctx, r, out)
}

// work returns the work of a moment, nil for a moment without a hook.
func (h *Hooks) work(moment agent.Moment) func(ctx context.Context, r *run, out io.Writer) error {
	switch moment {
	case agent.MomentSessionStart:
		return h.sessionStart
	case agent.MomentUserMessage:
		return h.userMessage
	case agent.MomentAction:
		return h.action
	case agent.MomentTurnEnd:
		return h.turnEnd
	case agent.MomentSessionEnd:
		return h.sessionEnd
	}
	return nil
}

// index returns the index of a turn as the API takes it.
func index(turn int) uint32 {
	return uint32(max(turn, 0)) //nolint:gosec // an index of a turn, far below the limit
}

// size returns the size of m as the client sends it, in JSON, which is larger than its binary
// encoding.
func size(m proto.Message) int {
	data, err := protojson.Marshal(m)
	if err != nil {
		return 0
	}
	return len(data)
}
