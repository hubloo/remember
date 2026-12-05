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

// hook is a hook of Remember at an event of Claude Code.
type hook struct {
	event  string
	moment agent.Moment
	// timeout is how many seconds Claude Code gives the hook.
	timeout int
	// async says that Claude Code runs the hook without waiting for it, and that the hook, told by
	// asyncFlag, takes the seconds its network needs.
	async bool
	// local says that the hook, told by localFlag, does the work of its moment on the machine
	// alone, which the hook of the same event the agent does not wait for completes.
	local bool
	// watch says that the hook, told by watchFlag, watches the recall it starts until it is ready,
	// within the timeout of its handler.
	watch bool
}

// hooks are the hooks Setup installs, at the events of Claude Code. The agent waits for neither the
// recall a message starts nor the end of a session: all they do is talk to the server, which a
// server far away takes seconds to answer over a new connection, while the agent needs nothing
// back. A message has two hooks: the one the agent waits for keeps its turn, before the end of the
// turn can run; the one it does not wait for starts the recall, then watches it until it is ready,
// for the actions to deliver it without a call of their own: 60 seconds, since nothing waits for
// it.
var hooks = []hook{
	{event: "SessionStart", moment: agent.MomentSessionStart, timeout: 10},
	{event: "UserPromptSubmit", moment: agent.MomentUserMessage, timeout: 10, local: true},
	{event: "UserPromptSubmit", moment: agent.MomentUserMessage, timeout: 60, async: true, watch: true},
	{event: "PostToolBatch", moment: agent.MomentAction, timeout: 10},
	{event: "Stop", moment: agent.MomentTurnEnd, timeout: 30},
	{event: "StopFailure", moment: agent.MomentTurnEnd, timeout: 30},
	{event: "SessionEnd", moment: agent.MomentSessionEnd, timeout: 10, async: true},
}

// The flags of the command of a hook, the only ones Remember writes there. A remember that does
// not know one ignores it, as it does any flag it does not know.
const (
	// asyncFlag tells a hook that the agent does not wait for it.
	asyncFlag = "--async"
	// localFlag tells a hook to do the work of its moment on the machine alone.
	localFlag = "--local"
	// watchFlag tells the hook of a message to watch its recall: its handler gives it the time,
	// which the handler of an older setup does not.
	watchFlag = "--watch"
)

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

// eventOf returns the event Setup installs the hooks of a moment at, the first for the end of a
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
