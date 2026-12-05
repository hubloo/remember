package claudecode_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// sessionID is the session of the inputs of the hooks of the tests.
const sessionID = "5f0c2a1e-7b3d-4c8e-9a61-2d4f6b8e0c13"

// lastAnswer is the final answer of the turn the inputs of the hooks end.
const lastAnswer = "The planner now keeps the beds without a crop, each as a row with no plants.\n\n" +
	"I added `TestPlanKeepsEmptyBeds` to cover it."

func TestItIsNamedClaudeCode(t *testing.T) {
	assert.Equal(t, "claude-code", claudecode.New(agent.Folders{}).Name())
}

// input returns what Claude Code gives the hook of a moment, with the fields of more.
func input(t *testing.T, moment agent.Moment, transcript string, more map[string]any) string {
	t.Helper()
	fields := map[string]any{
		"session_id":      sessionID,
		"transcript_path": transcript,
		"cwd":             "/work/garden",
		"permission_mode": "default",
	}
	switch moment {
	case agent.MomentSessionStart:
		fields["hook_event_name"], fields["source"], fields["model"] = "SessionStart", "startup", "claude-opus-5"
	case agent.MomentUserMessage:
		fields["hook_event_name"], fields["prompt"] = "UserPromptSubmit", "Make the planner keep the empty beds."
	case agent.MomentAction:
		fields["hook_event_name"] = "PostToolBatch"
		fields["tool_calls"] = []map[string]any{
			{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/work/garden/planner.go"}, "tool_use_id": "toolu_01", "tool_response": "1\tpackage garden"},
			{"tool_name": "Grep", "tool_input": map[string]any{"pattern": "Plan"}, "tool_use_id": "toolu_02", "tool_response": "planner.go"},
		}
	case agent.MomentTurnEnd:
		fields["hook_event_name"], fields["stop_hook_active"], fields["last_assistant_message"] = "Stop", false, lastAnswer
		fields["background_tasks"], fields["session_crons"] = []any{}, []any{}
	case agent.MomentSessionEnd:
		fields["hook_event_name"], fields["reason"] = "SessionEnd", "prompt_input_exit"
	}
	for key, value := range more {
		if value == nil {
			delete(fields, key)
		} else {
			fields[key] = value
		}
	}
	data, err := json.Marshal(fields)
	require.NoError(t, err)
	return string(data)
}
