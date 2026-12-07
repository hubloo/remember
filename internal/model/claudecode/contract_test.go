package claudecode_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/modeltest"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

func TestClaudeCodePassesTheContractOfAModel(t *testing.T) {
	modeltest.Run(t, func(t *testing.T) modeltest.Subject {
		f := newFakeClaude(t)
		spec := haiku
		spec.Effort = model.EffortMedium
		p := newPeople()
		p.give(theirs(""))
		return modeltest.Subject{
			Model:         newModelFor(t, f, spec, secrettest.NewFake(nil), p, serverEnv(t)),
			DefaultEffort: model.EffortMedium,
			Answer:        f.succeed,
			Refuse:        func() { f.printResult(map[string]any{"is_error": true, "stop_reason": "refusal"}) },
			Truncate:      func() { f.printResult(map[string]any{"is_error": true, "api_error": "max_output_tokens"}) },
			Overflow: func() {
				f.printResult(map[string]any{"is_error": true, "api_error_status": 400, "terminal_reason": "prompt_too_long"})
			},
			Reject:   func() { f.printResult(map[string]any{"is_error": true, "api_error_status": 401}) },
			Person:   somebody,
			Fail:     func() { f.printResult(map[string]any{"is_error": true, "api_error_status": 500}) },
			Hang:     f.hang,
			Received: func() (modeltest.Received, bool) { return received(t, f) },
		}
	})
}

// received reads the request the fake claude f received from how it ran.
func received(t *testing.T, f *fakeClaude) (modeltest.Received, bool) {
	t.Helper()
	if !f.ran() {
		return modeltest.Received{}, false
	}
	got := modeltest.Received{System: f.read("system"), Prompt: f.read("stdin"), Effort: model.Effort(f.settings().EffortLevel)}
	if bound, ok := f.env()["CLAUDE_CODE_MAX_OUTPUT_TOKENS"]; ok {
		got.MaxOutputTokens, _ = strconv.Atoi(bound)
	}
	for _, arg := range f.args() {
		if schema, ok := strings.CutPrefix(arg, "--json-schema="); ok {
			got.Schema = json.RawMessage(schema)
		}
	}
	return got, true
}
