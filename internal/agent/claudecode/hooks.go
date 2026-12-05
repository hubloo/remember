package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/hubloo/remember/internal/agent"
)

// sources maps how Claude Code says a session started to its source. A fork is a new session that
// holds the conversation of the one it came from, as a resumed one does.
var sources = map[string]agent.Source{
	"startup": agent.SourceStartup,
	"resume":  agent.SourceResume,
	"fork":    agent.SourceResume,
	"clear":   agent.SourceClear,
	"compact": agent.SourceCompact,
}

// reasons maps why Claude Code says a session ended to its reason. A session the user left for
// another with /resume is left as one they exited; a session ended for another reason has none
// Remember tells apart.
var reasons = map[string]agent.EndReason{
	"prompt_input_exit": agent.EndExited,
	"logout":            agent.EndExited,
	"resume":            agent.EndExited,
	"clear":             agent.EndCleared,
}

// input is what Claude Code gives a hook on its standard input, read field by field: a field of
// another type than Remember expects is left empty rather than failing the hook.
type input map[string]json.RawMessage

// text returns the string of a field; empty when it is missing or not a string.
func (in input) text(key string) string {
	var s string
	if json.Unmarshal(in[key], &s) != nil {
		return ""
	}
	return s
}

// tools returns the tools of an action: the one of a tool event, or each of a batch.
func (in input) tools() []string {
	if tool := in.text("tool_name"); tool != "" {
		return []string{tool}
	}
	var calls []json.RawMessage
	if json.Unmarshal(in["tool_calls"], &calls) != nil {
		return nil
	}
	var tools []string
	for _, raw := range calls {
		var call input
		if json.Unmarshal(raw, &call) != nil {
			continue
		}
		if tool := call.text("tool_name"); tool != "" {
			tools = append(tools, tool)
		}
	}
	return tools
}

func (c *claudeCode) Parse(_ context.Context, moment agent.Moment, r io.Reader) (agent.Event, bool, error) {
	if _, err := agent.ParseMoment(string(moment)); err != nil {
		return agent.Event{}, false, err
	}
	var in input
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return agent.Event{}, false, fmt.Errorf("read the input of the hook: %w", err)
	}
	name := in.text("hook_event_name")
	if name != "" && moments[name] != moment {
		return agent.Event{}, false, nil
	}
	// An event of a sub-agent or of a teammate is the work of another agent: the recall, the turns
	// and the session are the main agent's, and a sub-agent that read the recall would keep it to
	// itself.
	if in.text("agent_id") != "" {
		return agent.Event{}, false, nil
	}
	event := agent.Event{
		Moment:     moment,
		Name:       name,
		SessionID:  in.text("session_id"),
		TurnID:     in.text("prompt_id"),
		Folder:     in.text("cwd"),
		Transcript: in.text("transcript_path"),
	}
	switch moment {
	case agent.MomentSessionStart:
		event.Source = sources[in.text("source")]
	case agent.MomentUserMessage:
		event.Message = in.text("prompt")
	case agent.MomentAction:
		event.Tools = in.tools()
	case agent.MomentTurnEnd:
		// The last message of a turn that failed is the error of the API, not an answer.
		if name != "StopFailure" {
			event.Answer = in.text("last_assistant_message")
		}
	case agent.MomentSessionEnd:
		event.Reason = reasons[in.text("reason")]
	}
	return event, true, nil
}

// output is the answer of a hook that gives the model added context.
type output struct {
	HookSpecificOutput specific `json:"hookSpecificOutput"`
}

type specific struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

func (c *claudeCode) Answer(_ context.Context, w io.Writer, event agent.Event, added string) error {
	if added == "" {
		return nil
	}
	if !event.Moment.TakesContext() {
		return fmt.Errorf("%w: %s", agent.ErrNoContext, event.Moment)
	}
	// Claude Code wants the name of the event it ran the hook for in the answer.
	name := event.Name
	if moments[name] != event.Moment {
		name = eventOf(event.Moment)
	}
	data, err := marshal(output{HookSpecificOutput: specific{HookEventName: name, AdditionalContext: added}})
	if err != nil {
		return err
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write the answer of the hook: %w", err)
	}
	return nil
}
