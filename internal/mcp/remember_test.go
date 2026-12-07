package mcp_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/mcp"
	"github.com/hubloo/remember/internal/mcp/mocks"
)

func TestTheSessionHasThreeTools(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	tools, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)

	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	assert.Equal(t, []string{"get", "remember", "search"}, names)
}

func TestRememberIsListedWithItsSchema(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	tool, schema := listed(t, session, "remember")

	assert.Contains(t, tool.Description, "Never a secret")
	assert.Contains(t, tool.Description, "says whom it concerns")
	assert.False(t, tool.Annotations.ReadOnlyHint)
	assert.JSONEq(t, `{
		"type": "object",
		"properties": {
			"statement": {"type": "string", "description": "The fact, in one or a few sentences that say whom it concerns and need no context."},
			"why": {"type": "string", "description": "Why it matters: what it prevents or explains, who decided it."},
			"replaces": {"type": "integer", "minimum": 1, "description": "The id of the fact the statement corrects, which stops holding."},
			"forget": {"type": "integer", "minimum": 1, "description": "The id of what to delete for real, instead of a statement."}
		},
		"additionalProperties": false
	}`, schema)
}

func TestRememberSaysWhatTheMemoryDid(t *testing.T) {
	fact := mcp.Fact{Statement: "In this project, the tests run through colony.", Why: "The guard refuses go test.", Project: here}
	correction := fact
	correction.Replaces = 12
	memory := mocks.NewMemory(t)
	memory.EXPECT().Remember(mock.Anything, fact).Return(mcp.Remembered{ID: 95001}, nil).Once()
	memory.EXPECT().Remember(mock.Anything, fact).Return(mcp.Remembered{ID: 95001, Known: true}, nil).Once()
	memory.EXPECT().Remember(mock.Anything, correction).Return(mcp.Remembered{ID: 95002, Replaced: 12}, nil).Once()
	session := connect(t, memory, zerolog.Nop())
	args := map[string]any{"statement": " In this project, the tests run through colony. ", "why": "The guard refuses go test.\n"}

	added, isError := call(t, session, "remember", args)
	again, _ := call(t, session, "remember", args)
	args["replaces"] = 12
	replaced, _ := call(t, session, "remember", args)

	assert.False(t, isError)
	assert.Equal(t, "new #95001", added)
	assert.Equal(t, "already known as #95001", again)
	assert.Equal(t, "new #95002, replaces #12", replaced)
}

func TestRememberRefusesToReplaceWhatIsNotThere(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Remember(mock.Anything, mock.Anything).Return(mcp.Remembered{}, fmt.Errorf("replace: %w", mcp.ErrNotFound)).Once()
	session := connect(t, memory, zerolog.Nop())

	answer, isError := call(t, session, "remember", map[string]any{"statement": "The user prefers tabs.", "why": "The user said so.", "replaces": 12})

	assert.True(t, isError)
	assert.Equal(t, "#12 is not in the memory; nothing was written", answer)
}

func TestRememberRefusesToReplaceWhatIsNotAFact(t *testing.T) {
	for kind, want := range map[string]string{
		"thread": "#46 is a thread, not a fact: only a fact can be replaced, and nothing was written. " +
			"Remember the statement without replaces; a thread closes on its own at the end of a later session that finishes it",
		"summary": "#46 is a session summary, not a fact: only a fact can be replaced, and nothing was written. " +
			"Remember the statement without replaces",
		"entry": "#46 is a journal entry, not a fact: only a fact can be replaced, and nothing was written. " +
			"Remember the statement without replaces",
		"": "#46 is not a fact: only a fact can be replaced, and nothing was written. Remember the statement without replaces",
	} {
		memory := mocks.NewMemory(t)
		memory.EXPECT().Remember(mock.Anything, mock.Anything).
			Return(mcp.Remembered{}, fmt.Errorf("replace: %w", &mcp.NotAFactError{Kind: kind})).Once()
		session := connect(t, memory, zerolog.Nop())

		answer, isError := call(t, session, "remember", map[string]any{"statement": "The user prefers tabs.", "why": "The user said so.", "replaces": 46})

		assert.True(t, isError, kind)
		assert.Equal(t, want, answer, kind)
	}
	assert.EqualError(t, &mcp.NotAFactError{Kind: "thread"}, `the id names a record of kind "thread", not a fact`)
}

func TestRememberForgets(t *testing.T) {
	memory := mocks.NewMemory(t)
	memory.EXPECT().Forget(mock.Anything, mcp.ID(12)).Return(nil).Once()
	memory.EXPECT().Forget(mock.Anything, mcp.ID(13)).Return(nil).Once()
	memory.EXPECT().Forget(mock.Anything, mcp.ID(14)).Return(mcp.ErrNotFound).Once()
	session := connect(t, memory, zerolog.Nop())

	alone, isError := call(t, session, "remember", map[string]any{"forget": 12})
	withWhy, _ := call(t, session, "remember", map[string]any{"forget": 13, "why": "The user asked."})
	gone, goneIsError := call(t, session, "remember", map[string]any{"forget": 14})

	assert.False(t, isError)
	assert.Equal(t, "forgotten #12", alone)
	assert.Equal(t, "forgotten #13", withWhy, "a why goes nowhere")
	assert.True(t, goneIsError)
	assert.Equal(t, "#14 is not in the memory; nothing was forgotten", gone)
}

func TestRememberRefusesWhatIsNeitherAFactNorAForget(t *testing.T) {
	session := connect(t, mocks.NewMemory(t), zerolog.Nop())

	for _, refused := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "give a statement and why to remember it, or an id to forget"},
		{map[string]any{"why": "Because.", "replaces": 12}, "give a statement and why to remember it, or an id to forget"},
		{map[string]any{"statement": "Tabs.", "why": " "}, "give why the statement is worth remembering"},
		{map[string]any{"statement": "Tabs.", "why": "Because.", "forget": 3}, "give a statement to remember or an id to forget, not both"},
		{map[string]any{"forget": 3, "replaces": 2}, "give a statement to remember or an id to forget, not both"},
	} {
		answer, isError := call(t, session, "remember", refused.args)

		assert.True(t, isError, "%v", refused.args)
		assert.Equal(t, refused.want, answer, "%v", refused.args)
	}
	for _, args := range []map[string]any{{"forget": 0}, {"forget": "#12"}, {"replaces": -1, "statement": "Tabs.", "why": "Because."}} {
		answer, isError := call(t, session, "remember", args)

		assert.True(t, isError, "%v", args)
		assert.NotEmpty(t, answer, "%v: says why", args)
	}
}

func TestRememberTellsWhenTheMemoryFails(t *testing.T) {
	var log bytes.Buffer
	memory := mocks.NewMemory(t)
	memory.EXPECT().Remember(mock.Anything, mock.Anything).Return(mcp.Remembered{}, mcp.ErrUnreachable).Once()
	memory.EXPECT().Forget(mock.Anything, mcp.ID(12)).Return(errors.New("INTERNAL")).Once()
	session := connect(t, memory, zerolog.New(&log))

	written, writtenIsError := call(t, session, "remember", map[string]any{"statement": "A detail of the session.", "why": "A private reason."})
	forgotten, forgottenIsError := call(t, session, "remember", map[string]any{"forget": 12})

	assert.True(t, writtenIsError)
	assert.Equal(t, "the memory server is unreachable; nothing was written", written)
	assert.True(t, forgottenIsError)
	assert.Equal(t, "the memory failed (INTERNAL); it may be forgotten or not: forgetting it again is safe", forgotten)
	assert.Contains(t, log.String(), `"tool":"remember"`)
	assert.NotContains(t, log.String(), "detail of the session", "the log holds nothing of the session")
	assert.NotContains(t, log.String(), "private reason", "the log holds nothing of the session")
}
