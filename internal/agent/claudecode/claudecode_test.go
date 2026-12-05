package claudecode_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/agenttest"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// sessionID is the session of the inputs of the hooks of the tests, and promptID the turn of
// those of a turn.
const (
	sessionID = "5f0c2a1e-7b3d-4c8e-9a61-2d4f6b8e0c13"
	promptID  = "8a41c7d2-3e5f-4b6a-9c80-1d2e3f4a5b6c"
)

// lastAnswer is the final answer of the last turn of turns.jsonl.
const lastAnswer = "The planner now keeps the beds without a crop, each as a row with no plants.\n\n" +
	"I added `TestPlanKeepsEmptyBeds` to cover it."

func TestTheContract(t *testing.T) {
	agenttest.Run(t, newClaude(t, "2.1.340").agent, agenttest.Samples{
		Input: func(moment agent.Moment, transcript string) string {
			return input(t, moment, transcript, nil)
		},
		Transcript: fixture(t, "turns.jsonl"),
		Turn:       lastTurn,
		Seed: func(t *testing.T, home string) {
			t.Helper()
			write(t, filepath.Join(home, ".claude", "settings.json"), userSettings)
			write(t, filepath.Join(home, ".claude.json"), userConfig)
		},
		Own: []string{".claude.json"},
	})
}

func TestItIsNamedClaudeCode(t *testing.T) {
	assert.Equal(t, "claude-code", claudecode.New(agent.Folders{}).Name())
}

// lastTurn is the last turn of turns.jsonl.
var lastTurn = agent.Turn{
	ID:             "p-0009",
	Index:          2,
	Message:        "Here is the plan it printed; make it keep the empty beds, with a test.",
	Previous:       "Why does the planner skip the beds without a crop?",
	PreviousAnswer: "The planner skips a bed whose crop is empty: `Plan` gives no row for it.",
	Earlier:        []string{"Why does the planner skip the beds without a crop?"},
	Actions: []agent.Action{
		{
			Tool:   "Bash",
			Input:  `{"command":"go test ./...","description":"Run the tests"}`,
			Output: "Exit code 1\n--- FAIL: TestPlan (0.00s)\n    planner_test.go:12: got 2 rows, want 3\nFAIL",
			Failed: true,
		},
		{
			Tool: "Edit",
			Input: `{"file_path":"/work/garden/planner.go","old_string":"if bed.Crop == \"\" {\n\t\t\tcontinue",` +
				`"new_string":"if bed.Crop == \"\" {\n\t\t\trows = append(rows, Row{Bed: bed.Name})\n\t\t\tcontinue","replace_all":false}`,
			Output: "The file /work/garden/planner.go has been updated successfully.",
		},
		{
			Tool:   "Write",
			Input:  `{"file_path":"/work/garden/planner_test.go","content":"package garden\n\nfunc TestPlanKeepsEmptyBeds(t *testing.T) {}\n"}`,
			Output: "File created successfully at: /work/garden/planner_test.go",
		},
		{Tool: "Read", Input: `{"file_path":"/work/garden/plan.png"}`},
		{
			Tool:   "Edit",
			Input:  `{"file_path":"/work/garden/planner.go","old_string":"rows := []Row{}","new_string":"rows := make([]Row, 0, len(beds))"}`,
			Output: "The file /work/garden/planner.go has been updated successfully.",
		},
		{
			Tool:   "Bash",
			Input:  `{"command":"go test ./...","description":"Run the tests again"}`,
			Output: "ok  \tgarden\t0.012s",
		},
	},
	Answer: lastAnswer,
	Files:  []string{"/work/garden/planner.go", "/work/garden/planner_test.go"},
	Start:  time.Date(2026, 11, 2, 9, 5, 0, 0, time.UTC),
	End:    time.Date(2026, 11, 2, 9, 5, 17, 400_000_000, time.UTC),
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
		fields["prompt_id"] = promptID
	case agent.MomentAction:
		fields["hook_event_name"] = "PostToolBatch"
		fields["tool_calls"] = []map[string]any{
			{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/work/garden/planner.go"}, "tool_use_id": "toolu_01", "tool_response": "1\tpackage garden"},
			{"tool_name": "Grep", "tool_input": map[string]any{"pattern": "Plan"}, "tool_use_id": "toolu_02", "tool_response": "planner.go"},
		}
	case agent.MomentTurnEnd:
		fields["hook_event_name"], fields["stop_hook_active"], fields["last_assistant_message"] = "Stop", false, lastAnswer
		fields["prompt_id"] = promptID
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

// fixture returns a transcript of testdata.
func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(data)
}

func read(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(file))
	require.NoError(t, err)
	return string(data)
}

func write(t *testing.T, file, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
}
