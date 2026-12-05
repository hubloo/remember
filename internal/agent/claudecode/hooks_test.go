package claudecode_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

func parse(t *testing.T, moment agent.Moment, in string) (agent.Event, bool) {
	t.Helper()
	event, ok, err := claudecode.New(agent.Folders{}).Parse(t.Context(), moment, strings.NewReader(in))
	require.NoError(t, err)
	return event, ok
}

func TestTheStartOfASessionSaysHowItStarted(t *testing.T) {
	for source, want := range map[string]agent.Source{
		"startup":  agent.SourceStartup,
		"resume":   agent.SourceResume,
		"fork":     agent.SourceResume,
		"clear":    agent.SourceClear,
		"compact":  agent.SourceCompact,
		"teleport": "",
	} {
		event, ok := parse(t, agent.MomentSessionStart, input(t, agent.MomentSessionStart, "/t.jsonl", map[string]any{"source": source}))

		require.True(t, ok, source)
		assert.Equal(t, agent.Event{
			Moment: agent.MomentSessionStart, Name: "SessionStart", SessionID: sessionID,
			Folder: "/work/garden", Transcript: "/t.jsonl", Source: want,
		}, event, source)
	}
}

func TestAMessageOfTheUserCarriesItsText(t *testing.T) {
	event, ok := parse(t, agent.MomentUserMessage, input(t, agent.MomentUserMessage, "/t.jsonl", nil))

	require.True(t, ok)
	assert.Equal(t, agent.Event{
		Moment: agent.MomentUserMessage, Name: "UserPromptSubmit", SessionID: sessionID, TurnID: promptID,
		Folder: "/work/garden", Transcript: "/t.jsonl", Message: "Make the planner keep the empty beds.",
	}, event)
}

func TestABatchOfToolsIsOneAction(t *testing.T) {
	event, ok := parse(t, agent.MomentAction, input(t, agent.MomentAction, "/t.jsonl", nil))

	require.True(t, ok)
	assert.Equal(t, agent.Event{
		Moment: agent.MomentAction, Name: "PostToolBatch", SessionID: sessionID,
		Folder: "/work/garden", Transcript: "/t.jsonl", Tools: []string{"Read", "Grep"},
	}, event)
}

func TestTheOtherToolEventsAreActionsToo(t *testing.T) {
	for _, name := range []string{"PreToolUse", "PostToolUse", "PostToolUseFailure"} {
		in := input(t, agent.MomentAction, "/t.jsonl", map[string]any{
			"hook_event_name": name, "tool_calls": nil, "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./..."},
		})

		event, ok := parse(t, agent.MomentAction, in)

		require.True(t, ok, name)
		assert.Equal(t, name, event.Name)
		assert.Equal(t, []string{"Bash"}, event.Tools, name)
	}
}

func TestAnEventOfASubAgentIsNoEvent(t *testing.T) {
	for _, moment := range agent.Moments() {
		in := input(t, moment, "/t.jsonl", map[string]any{"agent_id": "a1b2c3", "agent_type": "Explore"})

		_, ok := parse(t, moment, in)

		assert.False(t, ok, moment)
	}
}

func TestTheEndOfATurnCarriesTheAnswer(t *testing.T) {
	event, ok := parse(t, agent.MomentTurnEnd, input(t, agent.MomentTurnEnd, "/t.jsonl", nil))

	require.True(t, ok)
	assert.Equal(t, agent.Event{
		Moment: agent.MomentTurnEnd, Name: "Stop", SessionID: sessionID, TurnID: promptID,
		Folder: "/work/garden", Transcript: "/t.jsonl", Answer: lastAnswer,
	}, event)
}

func TestATurnThatFailedHasNoAnswer(t *testing.T) {
	in := input(t, agent.MomentTurnEnd, "/t.jsonl", map[string]any{
		"hook_event_name": "StopFailure", "error": "server_error", "last_assistant_message": "API Error: Repeated 529 Overloaded errors",
	})

	event, ok := parse(t, agent.MomentTurnEnd, in)

	require.True(t, ok)
	assert.Equal(t, "StopFailure", event.Name)
	assert.Empty(t, event.Answer)
}

func TestTheEndOfASession(t *testing.T) {
	const transcript = "/home/gardener/.claude/projects/-work-garden/" + sessionID + ".jsonl"

	event, ok := parse(t, agent.MomentSessionEnd, input(t, agent.MomentSessionEnd, transcript, nil))

	require.True(t, ok)
	assert.Equal(t, agent.Event{
		Moment: agent.MomentSessionEnd, Name: "SessionEnd", SessionID: sessionID,
		Folder: "/work/garden", Transcript: transcript, Reason: agent.EndExited,
	}, event)
}

func TestTheEndOfASessionSaysWhyItEnded(t *testing.T) {
	for reason, want := range map[string]agent.EndReason{
		"prompt_input_exit":           agent.EndExited,
		"logout":                      agent.EndExited,
		"clear":                       agent.EndCleared,
		"resume":                      agent.EndExited,
		"other":                       "",
		"bypass_permissions_disabled": "",
	} {
		event, ok := parse(t, agent.MomentSessionEnd, input(t, agent.MomentSessionEnd, "/t.jsonl", map[string]any{"reason": reason}))

		require.True(t, ok, reason)
		assert.Equal(t, want, event.Reason, reason)
	}
}

func TestAnEventOfAnotherMomentIsNoEvent(t *testing.T) {
	for _, name := range []string{"UserPromptSubmit", "Notification", "SubagentStop", "SomethingNew"} {
		_, ok := parse(t, agent.MomentSessionStart, input(t, agent.MomentSessionStart, "/t.jsonl", map[string]any{"hook_event_name": name}))

		assert.False(t, ok, name)
	}
}

func TestAnInputWithoutItsEventIsTheMomentOfTheHook(t *testing.T) {
	event, ok := parse(t, agent.MomentUserMessage, `{"session_id": "s1", "prompt": "Plant beans."}`)

	require.True(t, ok)
	assert.Equal(t, agent.Event{Moment: agent.MomentUserMessage, SessionID: "s1", Message: "Plant beans."}, event)
}

func TestFieldsOfAnotherTypeAreLeftEmpty(t *testing.T) {
	event, ok := parse(t, agent.MomentAction, `{"session_id": 42, "hook_event_name": "PostToolBatch", "cwd": ["/work"],
		"tool_calls": [{"tool_name": 7}, "Bash", {"tool_name": "Read"}], "new_field": {"x": 1}}`)

	require.True(t, ok)
	assert.Equal(t, agent.Event{Moment: agent.MomentAction, Name: "PostToolBatch", Tools: []string{"Read"}}, event)
}

func TestToolCallsThatAreNotAListGiveNoTools(t *testing.T) {
	event, ok := parse(t, agent.MomentAction, `{"hook_event_name": "PostToolBatch", "tool_calls": "Read"}`)

	require.True(t, ok)
	assert.Empty(t, event.Tools)
}

func TestAnInputThatIsNotAnObjectFails(t *testing.T) {
	for _, in := range []string{"", "[]", `"SessionStart"`, "{"} {
		_, _, err := claudecode.New(agent.Folders{}).Parse(t.Context(), agent.MomentSessionStart, strings.NewReader(in))

		require.Error(t, err, in)
	}
}

func TestContextIsAnsweredAsTheEventOfTheHook(t *testing.T) {
	for moment, name := range map[agent.Moment]string{
		agent.MomentSessionStart: "SessionStart",
		agent.MomentUserMessage:  "UserPromptSubmit",
		agent.MomentAction:       "PostToolBatch",
	} {
		var out bytes.Buffer

		err := claudecode.New(agent.Folders{}).Answer(t.Context(), &out, agent.Event{Moment: moment, Name: name}, "Plots & beds <are> one thing.")

		require.NoError(t, err)
		assert.Equal(t, `{"hookSpecificOutput":{"hookEventName":"`+name+`","additionalContext":"Plots & beds <are> one thing."}}`+"\n", out.String())
	}
}

func TestContextAfterAToolEventNamesThatEvent(t *testing.T) {
	var out bytes.Buffer

	err := claudecode.New(agent.Folders{}).Answer(t.Context(), &out, agent.Event{Moment: agent.MomentAction, Name: "PostToolUse"}, "Recall.")

	require.NoError(t, err)
	assert.JSONEq(t, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"Recall."}}`, out.String())
}

func TestContextForAnEventWithoutItsNameNamesTheEventOfTheMoment(t *testing.T) {
	for _, name := range []string{"", "Stop"} {
		var out bytes.Buffer

		err := claudecode.New(agent.Folders{}).Answer(t.Context(), &out, agent.Event{Moment: agent.MomentAction, Name: name}, "Recall.")

		require.NoError(t, err)
		assert.JSONEq(t, `{"hookSpecificOutput":{"hookEventName":"PostToolBatch","additionalContext":"Recall."}}`, out.String(), name)
	}
}

func TestAnAnswerThatCannotBeWrittenFails(t *testing.T) {
	err := claudecode.New(agent.Folders{}).Answer(t.Context(), failingWriter{}, agent.Event{Moment: agent.MomentSessionStart}, "Recap.")

	require.Error(t, err)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }
