package journal_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/model"
)

// unbounded is a budget no turn reaches.
const unbounded = 1 << 30

// cutMarker matches the marker of a text cut.
const cutMarker = " bytes cut]\n"

// long returns a text of n bytes that starts with start and ends with end.
func long(start string, n int, end string) string {
	return start + strings.Repeat("x", n-len(start)-len(end)) + end
}

// prompted returns the input of the journal writer prompt for tr, budget bytes at most, as the
// model reads it.
func prompted(t *testing.T, tr journal.Trace, budget int) (string, input) {
	t.Helper()
	p, err := journal.Prompt(tr, budget)
	require.NoError(t, err)
	return p, readInput(t, model.Request{Prompt: p})
}

// assertOwnWhole asserts that in holds the message, the previous message, the answer and the files
// of tr whole.
func assertOwnWhole(t *testing.T, tr journal.Trace, in input) {
	t.Helper()
	assert.Equal(t, tr.UserMessage, in.Message)
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.Answer, in.Answer)
	assert.Equal(t, tr.FilesTouched, in.FilesTouched)
	assert.Zero(t, in.FilesLeftOut)
}

func TestPromptKeepsATurnWithinItsBudgetWhole(t *testing.T) {
	tr := turnTrace(session, 1)
	whole, _ := prompted(t, tr, unbounded)

	p, in := prompted(t, tr, len(whole))

	assert.Equal(t, whole, p)
	assertOwnWhole(t, tr, in)
	assert.NotContains(t, p, "left_out", "nothing was left out")
}

func TestPromptCutsTheLongestOutputFirst(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.Actions = []journal.Action{
		{Tool: "Bash", Input: "go test ./...", Output: long("ok ", 1000, " ok")},
		{Tool: "Bash", Input: "cat build.log", Output: long("start of the log", 4000, "end of the log")},
		{Tool: "Read", Input: "go.mod", Output: long("module ", 300, " go 1.26")},
	}
	whole, _ := prompted(t, tr, unbounded)
	budget := len(whole) - 2000

	p, in := prompted(t, tr, budget)

	assert.LessOrEqual(t, len(p), budget)
	assert.Greater(t, len(p), budget-16, "the cut is the least that fits")
	assertOwnWhole(t, tr, in)
	require.Len(t, in.Actions, 3)
	assert.Zero(t, in.ActionsLeftOut)
	assert.Equal(t, tr.Actions[0].Output, in.Actions[0].Output, "a shorter output is kept whole")
	assert.Equal(t, tr.Actions[2].Output, in.Actions[2].Output)
	cut := in.Actions[1].Output
	assert.True(t, strings.HasPrefix(cut, "start of the log"), "a text cut keeps its start")
	assert.True(t, strings.HasSuffix(cut, "end of the log"), "a text cut keeps its end")
	assert.Regexp(t, `\n\[\d+ bytes cut\]\n`, cut)
	for i, a := range in.Actions {
		assert.Equal(t, tr.Actions[i].Input, a.Input, "no input is cut while the outputs can be")
	}
}

func TestPromptCutsTheInputsOnceTheOutputsAreCut(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.Actions = []journal.Action{
		{Tool: "Write", Input: long("src/net/http/server.go: package http", 20*1024, "}"), Output: "written"},
		{Tool: "Bash", Input: "go test ./...", Output: long("--- FAIL", 30*1024, "FAIL")},
	}
	whole, _ := prompted(t, tr, unbounded)
	budget := len(whole) - 40*1024

	p, in := prompted(t, tr, budget)

	assert.LessOrEqual(t, len(p), budget)
	assertOwnWhole(t, tr, in)
	require.Len(t, in.Actions, 2)
	assert.Equal(t, "written", in.Actions[0].Output, "an output shorter than its marker stays whole")
	assert.Equal(t, fmt.Sprintf("\n[%d bytes cut]\n", 30*1024), in.Actions[1].Output,
		"the outputs are cut down to their marker before an input is cut")
	assert.True(t, strings.HasPrefix(in.Actions[0].Input, "src/net/http/server.go: package http"))
	assert.Contains(t, in.Actions[0].Input, cutMarker)
	assert.Equal(t, tr.Actions[1].Input, in.Actions[1].Input, "a shorter input is kept whole")
	assert.Equal(t, "Write", in.Actions[0].Tool)
}

func TestPromptLeavesOutTheFirstActionsOnceTheirTextsAreCut(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.Actions = nil
	for i := range 3000 {
		tr.Actions = append(tr.Actions, journal.Action{Tool: "Read", Input: fmt.Sprintf("file%d.go", i), Output: "package main"})
	}
	budget := 64 * 1024

	p, in := prompted(t, tr, budget)

	assert.LessOrEqual(t, len(p), budget)
	assertOwnWhole(t, tr, in)
	require.NotEmpty(t, in.Actions)
	assert.Positive(t, in.ActionsLeftOut)
	assert.Equal(t, len(tr.Actions), len(in.Actions)+in.ActionsLeftOut)
	assert.Equal(t, fmt.Sprintf("file%d.go", in.ActionsLeftOut), in.Actions[0].Input, "the first actions are left out")
	assert.Equal(t, "file2999.go", in.Actions[len(in.Actions)-1].Input, "the last action is kept")
	assert.Contains(t, p, fmt.Sprintf(`"actions_left_out": %d`, in.ActionsLeftOut))
}

func TestPromptCutsAMessageOverTheBudgetAloneAndKeepsTheRestOfTheTurnOfItsOwn(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.UserMessage = long("Le journal déborde : ", 1<<20, " fin du message é")

	p, in := prompted(t, tr, journal.PromptBudget)

	assert.LessOrEqual(t, len(p), journal.PromptBudget)
	assert.True(t, strings.HasPrefix(in.Message, "Le journal déborde : "))
	assert.True(t, strings.HasSuffix(in.Message, " fin du message é"))
	assert.Contains(t, in.Message, cutMarker)
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.Answer, in.Answer)
	assert.Equal(t, tr.FilesTouched, in.FilesTouched)
	assert.Empty(t, in.Actions, "the actions go before the message is cut")
	assert.Equal(t, 2, in.ActionsLeftOut)
}

func TestPromptCutsThePartsOfTheTurnOfItsOwnTheLongestFirst(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.UserMessage = long("message", 100*1024, "message")
	tr.Answer = long("answer", 90*1024, "answer")

	p, in := prompted(t, tr, journal.PromptBudget)

	assert.LessOrEqual(t, len(p), journal.PromptBudget)
	assert.Contains(t, in.Message, cutMarker)
	assert.Contains(t, in.Answer, cutMarker)
	assert.InDelta(t, len(in.Message), len(in.Answer), 16, "both are cut to the same length")
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.FilesTouched, in.FilesTouched)
}

func TestPromptLeavesOutTheLastFilesOnlyWhenThereAreTooMany(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.FilesTouched = nil
	for i := range 10000 {
		tr.FilesTouched = append(tr.FilesTouched, fmt.Sprintf("src/pkg%05d/file.go", i))
	}

	p, in := prompted(t, tr, journal.PromptBudget)

	assert.LessOrEqual(t, len(p), journal.PromptBudget)
	require.NotEmpty(t, in.FilesTouched)
	assert.Positive(t, in.FilesLeftOut)
	assert.Equal(t, tr.FilesTouched[:len(in.FilesTouched)], in.FilesTouched, "the first files are kept")
	assert.Equal(t, len(tr.FilesTouched), len(in.FilesTouched)+in.FilesLeftOut)
	assert.Contains(t, p, fmt.Sprintf(`"files_left_out": %d`, in.FilesLeftOut))
	assert.Equal(t, tr.UserMessage, in.Message)
	assert.Equal(t, tr.PreviousMessage, in.PreviousMessage)
	assert.Equal(t, tr.Answer, in.Answer)
}

func TestPromptMeasuresTheTurnAsTheModelReadsIt(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.Actions[0].Output = strings.Repeat("\x01", 64*1024) + "\x00"
	tr.Actions[1].Output = strings.Repeat("é", 32*1024)

	p, in := prompted(t, tr, 32*1024)

	assert.LessOrEqual(t, len(p), 32*1024, "a control character takes six bytes, escaped")
	assertOwnWhole(t, tr, in)
	for _, a := range in.Actions {
		assert.True(t, utf8.ValidString(a.Output))
		assert.NotContains(t, a.Output, "�", "a text is cut between two characters")
	}
}

func TestPromptOfATurnCutToTheBoneHoldsItsProjectAndItsMarkers(t *testing.T) {
	tr := turnTrace(session, 1)
	tr.UserMessage = long("message", 4096, "message")

	p, in := prompted(t, tr, 1)

	assert.Equal(t, golang.Key, in.Project)
	assert.Equal(t, fmt.Sprintf("\n[%d bytes cut]\n", 4096), in.Message)
	assert.Empty(t, in.Actions)
	assert.Empty(t, in.FilesTouched)
	assert.Equal(t, len(tr.FilesTouched), in.FilesLeftOut)
	assert.Greater(t, len(p), 1, "nothing smaller holds the turn")
}
