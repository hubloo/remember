// Package claudecode plugs Remember into Claude Code through its hooks and its MCP servers.
//
// Each moment of Remember is an event of Claude Code: SessionStart, UserPromptSubmit,
// PostToolBatch for the actions, Stop and StopFailure for the end of a turn, SessionEnd. The recap
// and the recall reach the model as the additionalContext of SessionStart and PostToolBatch.
// PostToolBatch runs once the tools of a batch have all returned, before the next call of the
// model: its context reaches the model at the same request as that of PreToolUse or PostToolUse
// would, the latest Remember can ask whether the recall is ready, and once for a batch of
// parallel tools, failed ones included.
package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/pkg/kit/config"
)

// name is the name the command line knows Claude Code by.
const name = "claude-code"

type claudeCode struct {
	folders agent.Folders
	binary  string
	environ []string
	// start runs claude: (*exec.Cmd).Run, but in the tests.
	start func(cmd *exec.Cmd) error
}

// Options say how claude, which Setup and Remove run, runs.
type Options struct {
	// Binary is the claude that runs: when empty, "claude", found on the PATH or where its
	// installers put it.
	Binary string
	// Environ is the environment claude runs in: that of the process when nil, with the folders of
	// the agent.
	Environ []string
}

// New returns Claude Code, its settings in the folder of folders: Config, or ~/.claude in Home.
func New(folders agent.Folders) agent.Agent {
	return NewWith(folders, Options{})
}

// NewWith returns Claude Code, its settings in the folder of folders, run as opts say.
func NewWith(folders agent.Folders, opts Options) agent.Agent {
	if opts.Binary == "" {
		opts.Binary = defaultBinary
	}
	if opts.Environ == nil {
		opts.Environ = config.Environ()
	}
	return &claudeCode{folders: folders, binary: opts.Binary, environ: opts.Environ, start: (*exec.Cmd).Run}
}

func (c *claudeCode) Name() string {
	return name
}

// hook is an event of Claude Code a hook of Remember runs at.
type hook struct {
	event  string
	moment agent.Moment
	// timeout is how many seconds Claude Code gives the hook.
	timeout int
}

// hooks are the events Setup installs a hook of Remember at. The hooks of the end of a session
// share a budget of 1.5 s, which the longest timeout among them raises: 5 s leave the hook the time
// to send what is left of the session without holding the exit long.
var hooks = []hook{
	{event: "SessionStart", moment: agent.MomentSessionStart, timeout: 10},
	{event: "UserPromptSubmit", moment: agent.MomentUserMessage, timeout: 10},
	{event: "PostToolBatch", moment: agent.MomentAction, timeout: 10},
	{event: "Stop", moment: agent.MomentTurnEnd, timeout: 30},
	{event: "StopFailure", moment: agent.MomentTurnEnd, timeout: 30},
	{event: "SessionEnd", moment: agent.MomentSessionEnd, timeout: 5},
}

// moments are the events of Claude Code Remember reads, and the moment of each. The tool events
// other than PostToolBatch are read too, for a hook a user installs there by hand.
var moments = map[string]agent.Moment{
	"SessionStart":       agent.MomentSessionStart,
	"UserPromptSubmit":   agent.MomentUserMessage,
	"PreToolUse":         agent.MomentAction,
	"PostToolUse":        agent.MomentAction,
	"PostToolUseFailure": agent.MomentAction,
	"PostToolBatch":      agent.MomentAction,
	"Stop":               agent.MomentTurnEnd,
	"StopFailure":        agent.MomentTurnEnd,
	"SessionEnd":         agent.MomentSessionEnd,
}

// eventOf returns the event Setup installs the hook of a moment at, the first for the end of a
// turn.
func eventOf(moment agent.Moment) string {
	for _, h := range hooks {
		if h.moment == moment {
			return h.event
		}
	}
	return ""
}

// marshal writes a value as compact JSON, without escaping the characters of HTML (a && in a
// command).
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, fmt.Errorf("write JSON: %w", err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
