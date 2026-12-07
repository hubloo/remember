package journal_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// change is the answer of the journal writer for the turn of turnTrace: one file it touched twice,
// one it did not touch, and spaces to collapse.
const change = `{"genre": "change", "line": "Made  ServeMux match the longest pattern\nin src/net/http/server.go.",
	"why": "A handler answered the requests of another pattern.",
	"files": ["src/net/http/server.go", "/etc/hosts", "src/net/http/server.go"]}`

// input is the input of the journal writer prompt, as the model reads it.
type input struct {
	Project         string `json:"project"`
	PreviousMessage string `json:"previous_message"`
	Message         string `json:"message"`
	Actions         []struct {
		Tool   string `json:"tool"`
		Input  string `json:"input"`
		Output string `json:"output"`
		Failed bool   `json:"failed"`
	} `json:"actions"`
	ActionsLeftOut int      `json:"actions_left_out"`
	Answer         string   `json:"answer"`
	FilesTouched   []string `json:"files_touched"`
	FilesLeftOut   int      `json:"files_left_out"`
}

func readInput(t *testing.T, req model.Request) input {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(req.Prompt))
	dec.DisallowUnknownFields()
	var in input
	require.NoError(t, dec.Decode(&in), "the prompt is the JSON of the turn")
	return in
}

func TestWriteWritesTheEntryOfATurnAndItsDocumentAndDeletesItsTrace(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	tr := turnTrace(session, 3)
	id := h.add(t, h.owner, 7, tr)

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	entries := h.written(t, h.owner, session)
	require.Len(t, entries, 1)
	e := entries[0]
	assert.NotZero(t, e.ID)
	assert.Equal(t, journal.Entry{
		ID:        e.ID,
		Session:   session,
		Turn:      3,
		Machine:   7,
		Project:   golang,
		Genre:     records.GenreChange,
		Line:      "Made ServeMux match the longest pattern in src/net/http/server.go.",
		Why:       "A handler answered the requests of another pattern.",
		Files:     []string{"src/net/http/server.go"},
		CreatedAt: tr.EndedAt,
	}, e)
	d, ok := h.documents.get(e.ID)
	require.True(t, ok, "the entry has its document")
	assert.Equal(t, h.owner, d.person)
	assert.Equal(t, search.Document{
		ID:           e.ID,
		Kind:         store.KindJournalEntry,
		Project:      golang.Key,
		Organization: golang.Organization,
		Session:      session,
		CreatedAt:    tr.EndedAt,
		Text:         e.Line + "\n" + e.Why + "\nsrc/net/http/server.go",
		FirstLine:    e.Line,
		Live:         true,
	}, d.Document)
	_, pending := h.pending(t, h.owner, id)
	assert.False(t, pending, "the trace is deleted")
}

func TestWriteAsksTheStrongModelWithTheJournalWriterPromptAndTheTurn(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	tr := turnTrace(session, 1)
	tr.Actions[1].Input = "<script> & </script>"
	id := h.add(t, h.owner, 7, tr)

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	assert.Equal(t, []jobs.Priority{jobs.PriorityJournal}, h.model.priorities)
	req := asked[0]
	assert.Contains(t, req.System, `"journal writer"`)
	assert.Contains(t, req.System, "Write in English, whatever the language of the session.")
	assert.Contains(t, req.System, "Never write a secret")
	assert.Contains(t, req.System, "Reformulate what the user said; never copy it.")
	assert.Contains(t, req.System, "25 words at most")
	assert.Contains(t, req.System, `"[N bytes cut]"`)
	assert.Positive(t, req.MaxOutputTokens)
	assert.Equal(t, h.owner, req.Person, "the work of the person of the turn")
	var schema struct {
		Properties map[string]struct {
			Enum      []string `json:"enum"`
			MaxLength int      `json:"maxLength"`
		} `json:"properties"`
		AdditionalProperties bool `json:"additionalProperties"`
	}
	require.NoError(t, json.Unmarshal(req.Schema, &schema))
	assert.ElementsMatch(t, []string{"trivial", "genre", "line", "why", "files"}, slices.Collect(maps.Keys(schema.Properties)))
	assert.Equal(t, []string{"change", "correction", "failure", "research", "decision"}, schema.Properties["genre"].Enum)
	assert.False(t, schema.AdditionalProperties)
	assert.Equal(t, 400, schema.Properties["line"].MaxLength)
	assert.Equal(t, 600, schema.Properties["why"].MaxLength)
	in := readInput(t, req)
	assert.Equal(t, golang.Key, in.Project)
	assert.Equal(t, tr.UserMessage, in.Message)
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.Answer, in.Answer)
	assert.Equal(t, tr.FilesTouched, in.FilesTouched)
	assert.NotContains(t, req.Prompt, "left_out", "nothing is left out of a short turn")
	var actions []journal.Action
	for _, a := range in.Actions {
		actions = append(actions, journal.Action{Tool: a.Tool, Input: a.Input, Output: a.Output, Failed: a.Failed})
	}
	assert.Equal(t, tr.Actions, actions)
	assert.Contains(t, req.Prompt, "<script> & </script>", "the prompt reads as the turn was written")
}

func TestWriteGivesTheModelNothingButItsTurn(t *testing.T) {
	h := newHarness(t)
	h.model.answer = `{"trivial": true}`
	mine := turnTrace(session, 1)
	mine.UserMessage = "Rename the handler of the mux."
	earlier := turnTrace(session, 2)
	earlier.UserMessage = "Another turn of the same session."
	earlier.Answer = "An answer of another turn."
	theirs := turnTrace(session, 1)
	theirs.UserMessage = "A message of another person."
	theirs.Answer = "An answer of another person."
	theirs.Actions = []journal.Action{{Tool: "Bash", Input: "cat their-notes.txt", Output: "their notes"}}
	theirs.FilesTouched = []string{"their-notes.txt"}
	theirs.Project.Key = "github.com/golang/tools"
	id := h.add(t, h.owner, 7, mine)
	h.add(t, h.owner, 7, earlier)
	h.add(t, h.other, 9, theirs)

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	for _, foreign := range []string{
		earlier.UserMessage, earlier.Answer,
		theirs.UserMessage, theirs.Answer, "their-notes.txt", "their notes", theirs.Project.Key,
	} {
		assert.NotContains(t, asked[0].Prompt, foreign)
		assert.NotContains(t, asked[0].System, foreign)
	}
	assert.Contains(t, asked[0].Prompt, mine.UserMessage)
}

func TestWriteOfATrivialTurnOnlyDeletesItsTrace(t *testing.T) {
	h := newHarness(t)
	h.model.answer = `{"trivial": true}`
	id := h.add(t, h.owner, 7, turnTrace(session, 1))

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	assert.Empty(t, h.written(t, h.owner, session))
	assert.Zero(t, h.documents.count())
	_, pending := h.pending(t, h.owner, id)
	assert.False(t, pending)
}

func TestWriteOfATurnOutsideAnyProjectWritesAnEntryOutsideAnyProject(t *testing.T) {
	h := newHarness(t)
	h.model.answer = `{"genre": "research", "line": "Listed the dotfiles.", "why": "To clean the home folder."}`
	tr := turnTrace(session, 1)
	tr.Project, tr.FilesTouched = project.Project{}, nil
	id := h.add(t, h.owner, 7, tr)

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	entries := h.written(t, h.owner, session)
	require.Len(t, entries, 1)
	assert.True(t, entries[0].Project.IsZero())
	assert.Nil(t, entries[0].Files)
	assert.Empty(t, readInput(t, h.model.asked()[0]).Project)
}

func TestWriteFailsOnAnAnswerOffItsSchemaAndKeepsTheTrace(t *testing.T) {
	for name, answer := range map[string]string{
		"not JSON":                 `The turn changed the mux.`,
		"a list":                   `[{"trivial": true}]`,
		"null":                     `null`,
		"an unknown field":         `{"genre": "change", "line": "Changed the mux.", "why": "It was wrong.", "files": [], "secret": "x"}`,
		"followed by more":         `{"trivial": true} {"trivial": true}`,
		"not trivial alone":        `{"trivial": false}`,
		"an unknown genre":         `{"genre": "refactor", "line": "Changed the mux.", "why": "It was wrong."}`,
		"no line":                  `{"genre": "change", "line": "  ", "why": "It was wrong."}`,
		"no why":                   `{"genre": "change", "line": "Changed the mux."}`,
		"a wrong type":             `{"genre": "change", "line": 3, "why": "It was wrong."}`,
		"a line of too many words": `{"genre": "change", "line": "` + words("mux", 51) + `", "why": "It was wrong."}`,
		"a line of too many bytes": `{"genre": "change", "line": "` + strings.Repeat("mux", 134) + `", "why": "It was wrong."}`,
		"a why of too many words":  `{"genre": "change", "line": "Changed the mux.", "why": "` + words("wrong", 81) + `"}`,
		"a why of too many bytes":  `{"genre": "change", "line": "Changed the mux.", "why": "` + strings.Repeat("wrong", 121) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.model.answer = answer
			id := h.add(t, h.owner, 7, turnTrace(session, 1))

			err := h.writer(t).Write(t.Context(), h.owner, id)

			require.ErrorIs(t, err, model.ErrFailed)
			for _, held := range []string{"mux", "refactor", "secret", "wrong"} {
				assert.NotContains(t, err.Error(), held, "the error says nothing of the answer")
			}
			assert.Empty(t, h.written(t, h.owner, session))
			assert.Zero(t, h.documents.count())
			_, pending := h.pending(t, h.owner, id)
			assert.True(t, pending)
		})
	}
}

// words returns n times word, a space between each.
func words(word string, n int) string {
	return strings.TrimSpace(strings.Repeat(word+" ", n))
}

func TestWriteKeepsAnEntryAtItsBounds(t *testing.T) {
	h := newHarness(t)
	line, why := words("mux", 50), words("pattern", 70)+" "+strings.Repeat("x", 40)
	h.model.answer = `{"genre": "change", "line": "` + line + `", "why": "` + why + `"}`
	id := h.add(t, h.owner, 7, turnTrace(session, 1))

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	entries := h.written(t, h.owner, session)
	require.Len(t, entries, 1)
	assert.Equal(t, line, entries[0].Line, "a line of 50 words is kept")
	assert.Len(t, entries[0].Why, 600, "a why of 600 bytes is kept")
}

func TestWriteFailsWithTheModelAndKeepsTheTrace(t *testing.T) {
	for _, failure := range []error{model.ErrUnavailable, model.ErrFailed, model.ErrTimeout, model.ErrRefused, model.ErrTruncated} {
		h := newHarness(t)
		h.model.err = failure
		id := h.add(t, h.owner, 7, turnTrace(session, 1))

		err := h.writer(t).Write(t.Context(), h.owner, id)

		require.ErrorIs(t, err, failure)
		_, pending := h.pending(t, h.owner, id)
		assert.True(t, pending, "%v", failure)
		assert.Len(t, h.model.asked(), 1, "%v is not asked again", failure)
	}
}

// megabyteTurn returns a turn of 1 MiB, the most a machine sends: 64 actions of 16 KiB each.
func megabyteTurn() journal.Trace {
	tr := turnTrace(session, 1)
	tr.Actions = nil
	for i := range 64 {
		tr.Actions = append(tr.Actions, journal.Action{
			Tool:   "Bash",
			Input:  long(fmt.Sprintf("go test ./src/net/http/... # run %d", i), 1024, ""),
			Output: long("=== RUN TestServeMux", 15*1024, "--- FAIL: TestServeMux"),
			Failed: true,
		})
	}
	return tr
}

func TestWriteBoundsThePromptOfATurnOfOneMiB(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	tr := megabyteTurn()
	id := h.add(t, h.owner, 7, tr)

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	asked := h.model.asked()
	require.Len(t, asked, 1)
	assert.LessOrEqual(t, len(asked[0].Prompt), journal.PromptBudget)
	in := readInput(t, asked[0])
	assert.Equal(t, tr.UserMessage, in.Message)
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.Answer, in.Answer)
	assert.Equal(t, tr.FilesTouched, in.FilesTouched)
	require.Len(t, in.Actions, len(tr.Actions), "cutting the outputs is enough")
	for i, a := range in.Actions {
		assert.Equal(t, tr.Actions[i].Input, a.Input)
		assert.True(t, strings.HasPrefix(a.Output, "=== RUN TestServeMux"))
		assert.True(t, strings.HasSuffix(a.Output, "--- FAIL: TestServeMux"))
		assert.Contains(t, a.Output, cutMarker)
	}
	assert.Len(t, h.written(t, h.owner, session), 1, "the entry of the turn is written")
}

func TestWriteAsksAgainWithHalfTheBudgetForAPromptTooLong(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	h.model.fails = []error{fmt.Errorf("%w: over what the model reads", model.ErrPromptTooLong)}
	id := h.add(t, h.owner, 7, megabyteTurn())

	require.NoError(t, h.writer(t).Write(t.Context(), h.owner, id))

	asked := h.model.asked()
	require.Len(t, asked, 2)
	assert.Greater(t, len(asked[0].Prompt), journal.PromptBudget/2)
	assert.LessOrEqual(t, len(asked[1].Prompt), journal.PromptBudget/2)
	assert.Equal(t, asked[0].System, asked[1].System)
	assert.Equal(t, []jobs.Priority{jobs.PriorityJournal, jobs.PriorityJournal}, h.model.priorities)
	assert.Len(t, h.written(t, h.owner, session), 1)
	_, pending := h.pending(t, h.owner, id)
	assert.False(t, pending)
}

func TestWriteFailsOnAPromptTooLongAtHalfTheBudgetAndKeepsTheTrace(t *testing.T) {
	h := newHarness(t)
	h.model.err = model.ErrPromptTooLong
	id := h.add(t, h.owner, 7, megabyteTurn())

	err := h.writer(t).Write(t.Context(), h.owner, id)

	require.ErrorIs(t, err, model.ErrPromptTooLong)
	assert.Len(t, h.model.asked(), 2, "asked again once")
	_, pending := h.pending(t, h.owner, id)
	assert.True(t, pending)
}

func TestWriteFindsNoTraceThePersonDoesNotHold(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	id := h.add(t, h.owner, 7, turnTrace(session, 1))
	w := h.writer(t)

	require.ErrorIs(t, w.Write(t.Context(), h.other, id), journal.ErrTraceNotFound)
	require.ErrorIs(t, w.Write(t.Context(), h.owner, id+1), journal.ErrTraceNotFound)

	assert.Empty(t, h.model.asked(), "the model is not asked for a trace not found")
	_, pending := h.pending(t, h.owner, id)
	assert.True(t, pending)
}

func TestWriteWritesNothingForATraceAnotherRunWroteMeanwhile(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	id := h.add(t, h.owner, 7, turnTrace(session, 1))
	h.model.during = func() { h.deleteTrace(t, h.owner, id) }

	err := h.writer(t).Write(t.Context(), h.owner, id)

	require.ErrorIs(t, err, journal.ErrTraceNotFound)
	assert.Empty(t, h.written(t, h.owner, session))
	assert.Zero(t, h.documents.count())
}

func TestWriteUndoesTheEntryWhenItsDocumentCannotBeWritten(t *testing.T) {
	h := newHarness(t)
	h.model.answer = change
	h.documents.err = errFailure
	id := h.add(t, h.owner, 7, turnTrace(session, 1))

	err := h.writer(t).Write(t.Context(), h.owner, id)

	require.ErrorIs(t, err, errFailure)
	assert.Empty(t, h.written(t, h.owner, session), "the entry is undone with its unit of work")
	_, pending := h.pending(t, h.owner, id)
	assert.True(t, pending)
}

func TestNewWriterNeedsTheStrongModel(t *testing.T) {
	h := newHarness(t)

	_, err := journal.NewWriter(h.store, h.traces, h.entries, h.documentsRepository(), registry{})

	require.ErrorIs(t, err, model.ErrUnknownRole)
}
