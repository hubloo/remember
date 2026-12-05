package claudecode_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// turnOf reads the last turn of a transcript of testdata, at the end of a turn that gives no
// answer of its own.
func turnOf(t *testing.T, name string) agent.Turn {
	t.Helper()
	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentTurnEnd, Transcript: filepath.Join("testdata", name),
	})
	require.NoError(t, err)
	return turn
}

func TestTheLastTurnIsReadFromTheTranscript(t *testing.T) {
	assert.Equal(t, lastTurn, turnOf(t, "turns.jsonl"))
}

func TestTheAnswerOfTheEventWinsOverTheTranscript(t *testing.T) {
	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentTurnEnd, Transcript: filepath.Join("testdata", "turns.jsonl"), Answer: "The beds stay.",
	})

	require.NoError(t, err)
	assert.Equal(t, "The beds stay.", turn.Answer)
}

func TestATurnGoesOnAcrossACompaction(t *testing.T) {
	turn := turnOf(t, "compacted.jsonl")

	assert.Equal(t, agent.Turn{
		ID:             "p-0035",
		Index:          2,
		Message:        "Now do the same in the exporter.",
		Previous:       "Rename the Bed type to Plot across the planner.",
		PreviousAnswer: "The planner now speaks of plots.",
		Earlier:        []string{"Rename the Bed type to Plot across the planner."},
		Actions: []agent.Action{
			{
				Tool:   "Edit",
				Input:  `{"file_path":"/work/garden/exporter.go","old_string":"func Export(beds []Bed)","new_string":"func Export(plots []Plot)"}`,
				Output: "The file /work/garden/exporter.go has been updated successfully.",
			},
			{
				Tool:   "Edit",
				Input:  `{"file_path":"/work/garden/exporter_test.go","old_string":"[]Bed{","new_string":"[]Plot{"}`,
				Output: "The file /work/garden/exporter_test.go has been updated successfully.",
			},
		},
		Answer: "The exporter and its tests now speak of plots too.",
		Files:  []string{"/work/garden/exporter.go", "/work/garden/exporter_test.go"},
		Start:  time.Date(2026, 11, 3, 10, 10, 0, 0, time.UTC),
		End:    time.Date(2026, 11, 3, 10, 12, 9, 0, time.UTC),
	}, turn)
}

func TestAResumedSessionGoesOnFromTheTurnBefore(t *testing.T) {
	turn := turnOf(t, "resumed.jsonl")

	assert.Equal(t, 2, turn.Index, "the command that changed the model started no turn")
	assert.Equal(t, "Add beans to them.", turn.Message)
	assert.Equal(t, "Which crops does the planner know?", turn.Previous)
	assert.Equal(t, "It knows carrots, leeks and tomatoes, listed in crops.go.", turn.PreviousAnswer)
	assert.Equal(t, "The planner knows beans now.", turn.Answer)
	assert.Equal(t, []string{"/work/garden/crops.go"}, turn.Files)
	assert.Equal(t, time.Date(2026, 11, 4, 18, 31, 0, 0, time.UTC), turn.Start)
}

func TestATurnClaudeCodeStartedItselfIsATurn(t *testing.T) {
	turn := turnOf(t, "commands.jsonl")

	assert.Equal(t, agent.Turn{
		ID:    "p-0060",
		Index: 2,
		Message: "<task-notification>\n<task-id>bk1</task-id>\n<status>completed</status>\n" +
			"<summary>Background command \"Run the benchmarks\" completed (exit code 0)</summary>\n</task-notification>",
		Previous:       "/review the exporter",
		PreviousAnswer: "The exporter reads well; the benchmarks are running.",
		Earlier:        []string{"/review the exporter"},
		Answer:         "The benchmarks finished: exporting 1,000 plots takes 2 ms.",
		Start:          time.Date(2026, 11, 5, 14, 2, 0, 0, time.UTC),
		End:            time.Date(2026, 11, 5, 14, 2, 4, 0, time.UTC),
	}, turn)
}

func TestAnInterruptionStartsNoTurn(t *testing.T) {
	turn := turnOf(t, "interrupted.jsonl")

	assert.Equal(t, 2, turn.Index)
	assert.Equal(t, "Never mind, list the beds instead.", turn.Message)
	assert.Equal(t, "Draw the plan as ASCII art.", turn.Previous)
	assert.Empty(t, turn.PreviousAnswer, "the user stopped the turn before on a tool")
	assert.Equal(t, []agent.Action{{
		Tool: "Bash", Input: `{"command":"go run ./cmd/beds","description":"List the beds"}`, Output: "north\nsouth\ngreenhouse",
	}}, turn.Actions)
	assert.Empty(t, turn.Answer, "the user stopped the turn before any answer")
}

func TestATurnThatFailedKeepsItsActionsAndNoAnswer(t *testing.T) {
	turn := turnOf(t, "failed.jsonl")

	assert.Equal(t, 1, turn.Index)
	assert.Equal(t, "Explain the exporter.", turn.Message)
	assert.Empty(t, turn.Previous)
	assert.Empty(t, turn.PreviousAnswer)
	assert.Empty(t, turn.Earlier)
	assert.Equal(t, []agent.Action{{Tool: "Read", Input: `{"file_path":"/work/garden/exporter.go"}`, Output: "1\tpackage garden\n"}}, turn.Actions)
	assert.Empty(t, turn.Answer, "the error of the API and the text before the tool are no answer")
	assert.Empty(t, turn.Files)
}

func TestTheAnswerBeforeIsWhatTheAgentWroteAfterItsLastTool(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Where are the beds named?"),
		text("Let me look."),
		toolUse("Grep", "t1", `{"pattern":"Name"}`),
		toolResult("t1", `"bed.go"`, false),
		`{"type":"assistant","message":{"model":"claude-opus-5","content":[`+
			`{"type":"tool_use","id":"t2","name":"Read","input":{}},{"type":"text","text":"In bed.go,"}]}}`,
		text("next to their crops."),
		`{"type":"assistant","isApiErrorMessage":true,"message":{"model":"<synthetic>","content":[{"type":"text","text":"API Error"}]}}`,
		prompt("u2", "Rename them."),
		text("Renamed."),
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, "In bed.go,\n\nnext to their crops.", turn.PreviousAnswer)
}

// apiError is the line Claude Code writes when a request to the model fails.
const apiError = `{"type":"assistant","isApiErrorMessage":true,"message":{"role":"assistant","model":"<synthetic>",` +
	`"content":[{"type":"text","text":"API Error: 400 overloaded"}]}}`

// placesOf returns the place of the last turn of a transcript at each moment that reads one, and
// the place of the turn a new message would start.
func placesOf(t *testing.T, path string) (turnEnd, sessionEnd, next int) {
	t.Helper()
	cc := claudecode.New(agent.Folders{})
	places := make([]int, 0, 3)
	for _, moment := range []agent.Moment{agent.MomentTurnEnd, agent.MomentSessionEnd, agent.MomentUserMessage} {
		turn, err := cc.LastTurn(t.Context(), agent.Event{Moment: moment, Transcript: path, Message: "Next."})
		require.NoError(t, err, moment)
		places = append(places, turn.Index)
	}
	return places[0], places[1], places[2]
}

func TestAMessageAnErrorAnsweredTakesAPlace(t *testing.T) {
	failed := transcript(t, prompt("u1", "Plant beans."), text("Planted."), prompt("u2", "Water them."), apiError)
	after := transcript(t, prompt("u1", "Plant beans."), text("Planted."), prompt("u2", "Water them."), apiError,
		prompt("u3", "Water them, please."), text("Watered."))

	turnEnd, sessionEnd, next := placesOf(t, failed)
	assert.Equal(t, []int{2, 2, 3}, []int{turnEnd, sessionEnd, next})
	turnEnd, sessionEnd, next = placesOf(t, after)
	assert.Equal(t, []int{3, 3, 4}, []int{turnEnd, sessionEnd, next})

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Moment: agent.MomentTurnEnd, Transcript: after})
	require.NoError(t, err)
	assert.Equal(t, "Water them.", turn.Previous)
	assert.Empty(t, turn.PreviousAnswer, "an error of the API is no answer")
	assert.Equal(t, []string{"Plant beans.", "Water them."}, turn.Earlier)
}

func TestAMessageInterruptedBeforeAnyReplyTakesAPlace(t *testing.T) {
	path := transcript(t, prompt("u1", "Plant beans."), text("Planted."), prompt("u2", "Draw the plan."),
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		prompt("u3", "List the beds instead."), text("North, south."))

	turnEnd, sessionEnd, next := placesOf(t, path)

	assert.Equal(t, []int{3, 3, 4}, []int{turnEnd, sessionEnd, next})
}

func TestAMessageTakenBackTakesNoPlace(t *testing.T) {
	// Esc before the agent replied gives the message back to the user, and leaves it alone in the
	// transcript: the message the user sends then takes its place.
	path := transcript(t, prompt("u1", "Plant beans."), text("Planted."), prompt("u2", "Draw"),
		prompt("u3", "Draw the plan."), text("Drawn."))

	turnEnd, sessionEnd, next := placesOf(t, path)

	assert.Equal(t, []int{2, 2, 3}, []int{turnEnd, sessionEnd, next})
}

func TestASessionThatEndsOnACommandEndsOnItsLastTurn(t *testing.T) {
	path := transcript(t, prompt("u1", "Plant beans."), text("Planted."),
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>Caveat</local-command-caveat>"}}`,
		prompt("u2", "<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args>haiku</command-args>"),
		prompt("u3", "<local-command-stdout>Set model to Haiku</local-command-stdout>"),
		`{"type":"system","subtype":"local_command"}`,
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Moment: agent.MomentSessionEnd, Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, 1, turn.Index)
	assert.Equal(t, "Plant beans.", turn.Message)
	assert.Equal(t, "Planted.", turn.Answer)
	_, _, next := placesOf(t, path)
	assert.Equal(t, 2, next)
}

func TestAMessageSentWhileTheAgentWorksJoinsItsTurn(t *testing.T) {
	cc := claudecode.New(agent.Folders{})
	path := filepath.Join("testdata", "queued.jsonl")

	queued, err := cc.LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentUserMessage, TurnID: "p-0104", Transcript: path, Message: "Leeks too.",
	})
	require.NoError(t, err)
	ended, err := cc.LastTurn(t.Context(), agent.Event{Moment: agent.MomentTurnEnd, TurnID: "p-0104", Transcript: path})
	require.NoError(t, err)
	next, err := cc.LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentUserMessage, TurnID: "p-0110", Transcript: path, Message: "Water them.",
	})
	require.NoError(t, err)

	assert.Equal(t, agent.Turn{
		ID: "p-0104", Index: 2, Message: "Leeks too.", Previous: "Which beds are empty?",
		PreviousAnswer: "The north bed is empty.", Earlier: []string{"Which beds are empty?"},
	}, queued)
	assert.Equal(t, "p-0104", ended.ID)
	assert.Equal(t, 2, ended.Index)
	assert.Equal(t, "Plant beans in it, and run the tests.", ended.Message)
	assert.Equal(t, "Beans and leeks are in the north bed, and the tests pass.", ended.Answer)
	assert.Equal(t, agent.Turn{
		ID: "p-0110", Index: 3, Message: "Water them.", Previous: "Plant beans in it, and run the tests.",
		PreviousAnswer: "Beans and leeks are in the north bed, and the tests pass.",
		Earlier:        []string{"Which beds are empty?", "Plant beans in it, and run the tests."},
	}, next)
}

func TestAMessageTheTranscriptHoldsByItsIDStartsItsTurn(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Plant beans."),
		text("Planted."),
		`{"type":"user","promptId":"p2","uuid":"u2","message":{"role":"user","content":"Water them."}}`,
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentUserMessage, TurnID: "p2", Transcript: path, Message: "Water them.",
	})

	require.NoError(t, err)
	assert.Equal(t, agent.Turn{
		ID: "p2", Index: 2, Message: "Water them.", Previous: "Plant beans.", PreviousAnswer: "Planted.", Earlier: []string{"Plant beans."},
	}, turn)
}

func TestASessionWithoutATranscriptEndsWithoutATurn(t *testing.T) {
	_, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentSessionEnd, Transcript: filepath.Join(t.TempDir(), "gone.jsonl"),
	})

	require.ErrorIs(t, err, agent.ErrNoTurn)
}

func TestALineOfTheAgentCountsWhateverItsToolWasGiven(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Record a result of a tool."),
		toolUse("Write", "t1", `{"file_path":"/work/garden/result.json","content":{"type":"tool_result","tool_use_id":"t0"}}`),
		prompt("u2", "Now read it."),
		text("It holds a result."),
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, 2, turn.Index)
	assert.Equal(t, "Record a result of a tool.", turn.Previous)
}

func TestAFailedChangeTouchesNoFile(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Start from an empty list of beds."),
		toolUse("Edit", "t1", `{"file_path":"/work/garden/a.go","old_string":"beds := nil","new_string":"beds := []Bed{}"}`),
		toolResult("t1", `"<tool_use_error>String to replace not found in file.</tool_use_error>"`, true),
		toolUse("NotebookEdit", "t2", `{"notebook_path":"/work/garden/plan.ipynb","new_source":"x"}`),
		toolResult("t2", `[{"type":"text","text":"Updated cell"},{"type":"text","text":"in plan.ipynb"}]`, false),
		toolUse("MultiEdit", "t3", `{"file_path":7}`),
		toolUse("Write", "t4", `"not an object"`),
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, []string{"/work/garden/plan.ipynb"}, turn.Files)
	assert.True(t, turn.Actions[0].Failed)
	assert.Equal(t, "Updated cell\nin plan.ipynb", turn.Actions[1].Output)
	assert.Empty(t, turn.Actions[2].Output, "no result yet")
}

func TestAPromptOfImagesAloneStartsATurn(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Plant beans."),
		text("Planted."),
		`{"type":"user","uuid":"u2","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]}}`,
		text("A plan of the garden."),
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, "u2", turn.ID)
	assert.Empty(t, turn.Message)
	assert.Equal(t, "Plant beans.", turn.Previous)
}

func TestLinesThatAreNotTheConversationAreLeftOut(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Plant beans."),
		"not JSON",
		`{"no":"type"}`,
		`{"type":"user","uuid":"u2","message":{"role":"user","content":"   "}}`,
		`{"type":"user","uuid":"u3","message":{"role":"user","content":[{"type":"text","text":"<bash-input>ls</bash-input>"}]}}`,
		`{"type":"user","uuid":"u4","message":{"role":"user","content":{"odd":"content"}}}`,
		`{"type":"assistant","message":{"content":"not blocks"}}`,
		"",
		text("Planted."),
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, "u1", turn.ID)
	assert.Equal(t, "Planted.", turn.Answer)
}

func TestATagInAMessageIsPartOfIt(t *testing.T) {
	path := transcript(t, prompt("u1", "Why does <command-name>/plant</command-name> print nothing?"), text("It prints to the log."))

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, "Why does <command-name>/plant</command-name> print nothing?", turn.Message)
}

func TestATranscriptWithoutATurnHasNoLastTurn(t *testing.T) {
	path := transcript(t,
		`{"type":"queue-operation","operation":"enqueue"}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"Caveat"}}`,
		`{"type":"user","isSidechain":true,"message":{"role":"user","content":"Find the callers."}}`,
	)

	_, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.ErrorIs(t, err, agent.ErrNoTurn)
}

func TestALongTranscriptIsReadFromItsEnd(t *testing.T) {
	lines := make([]string, 0, 1200)
	for i := range 300 {
		lines = append(lines,
			prompt(fmt.Sprintf("u%d", i), fmt.Sprintf("Plant row %d.", i)),
			toolUse("Bash", fmt.Sprintf("t%d", i), `{"command":"plant"}`),
			toolResult(fmt.Sprintf("t%d", i), `"`+strings.Repeat("seed ", 200)+`"`, false),
			text(fmt.Sprintf("Row %d planted.", i)),
		)
	}
	// A result longer than what the reader reads at once.
	lines[len(lines)-2] = toolResult("t299", `"`+strings.Repeat("seed ", 60_000)+`"`, false)
	path := transcript(t, lines...)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: path})

	require.NoError(t, err)
	assert.Equal(t, 300, turn.Index)
	assert.Equal(t, "Plant row 299.", turn.Message)
	assert.Equal(t, "Plant row 298.", turn.Previous)
	assert.Equal(t, "Row 298 planted.", turn.PreviousAnswer)
	assert.Equal(t, []string{"Plant row 294.", "Plant row 295.", "Plant row 296.", "Plant row 297.", "Plant row 298."}, turn.Earlier)
	assert.Equal(t, "Row 299 planted.", turn.Answer)
	require.Len(t, turn.Actions, 1)
	assert.Len(t, turn.Actions[0].Output, 300_000)
}

func TestAWholeTranscriptWithoutATurnIsReadUntilTheContextEnds(t *testing.T) {
	lines := make([]string, 0, 1000)
	for range 1000 {
		lines = append(lines, text("Still working."))
	}
	path := transcript(t, lines...)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := claudecode.New(agent.Folders{}).LastTurn(ctx, agent.Event{Transcript: path})

	require.ErrorIs(t, err, context.Canceled)
}

func TestAMessageTheTranscriptHoldsAlreadyStartsTheTurn(t *testing.T) {
	path := transcript(t,
		prompt("u1", "Plant beans."),
		text("Planted."),
		prompt("u2", "Water them."),
		`{"type":"attachment","attachment":{"type":"hook_additional_context","content":["Beans need little water."]}}`,
	)

	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{
		Moment: agent.MomentUserMessage, Transcript: path, Message: "Water them.",
	})

	require.NoError(t, err)
	assert.Equal(t, agent.Turn{
		Index: 2, Message: "Water them.", Previous: "Plant beans.", PreviousAnswer: "Planted.", Earlier: []string{"Plant beans."},
	}, turn)
}

func TestAMessageOfASessionWithoutATranscriptStartsItsFirstTurn(t *testing.T) {
	turn, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Moment: agent.MomentUserMessage, Message: "Plant beans."})

	require.NoError(t, err)
	assert.Equal(t, agent.Turn{Index: 1, Message: "Plant beans."}, turn)
}

func TestAMessageWithATranscriptThatCannotBeReadFails(t *testing.T) {
	_, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Moment: agent.MomentUserMessage, Transcript: t.TempDir()})

	require.Error(t, err)
}

func TestATranscriptThatIsNotThereFails(t *testing.T) {
	_, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: filepath.Join(t.TempDir(), "gone.jsonl")})

	require.Error(t, err)
	assert.NotErrorIs(t, err, agent.ErrNoTurn)
}

func TestAFolderIsNoTranscript(t *testing.T) {
	_, err := claudecode.New(agent.Folders{}).LastTurn(t.Context(), agent.Event{Transcript: t.TempDir()})

	require.Error(t, err)
}

// transcript writes the lines of a transcript into a file of its own.
func transcript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))
	return path
}

func prompt(uuid, message string) string {
	return line(map[string]any{"type": "user", "uuid": uuid, "message": map[string]any{"role": "user", "content": message}})
}

func text(answer string) string {
	return line(map[string]any{"type": "assistant", "message": map[string]any{
		"role": "assistant", "content": []map[string]any{{"type": "text", "text": answer}},
	}})
}

func toolUse(tool, id, input string) string {
	return line(map[string]any{"type": "assistant", "message": map[string]any{
		"role": "assistant", "content": []map[string]any{{"type": "tool_use", "id": id, "name": tool, "input": json.RawMessage(input)}},
	}})
}

func toolResult(id, content string, failed bool) string {
	return line(map[string]any{"type": "user", "message": map[string]any{
		"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": id, "content": json.RawMessage(content), "is_error": failed}},
	}})
}

func line(fields map[string]any) string {
	data, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return string(data)
}
