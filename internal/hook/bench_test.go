package hook_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// BenchmarkMoments measures the hook of each moment of a session of 50 turns of 10 actions each,
// against a server that answers at once:
//
//	colony run test:package -- ./internal/hook -run '^$' -bench Moments
func BenchmarkMoments(b *testing.B) {
	m := newMachine(b)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})
	for turn := range 50 {
		m.message(fmt.Sprintf("Turn %d: why does the planner skip the beds?", turn))
		for i := range 10 {
			m.tool("Read", map[string]any{"file_path": filepath.Join(m.folder, fmt.Sprintf("f%d.go", i))}, strings.Repeat("line of code\n", 200))
		}
		m.answer("Because they have no crop.")
	}
	m.flush()
	m.server.answerRecall(51, ready)
	for _, moment := range []struct {
		name  agent.Moment
		input map[string]any
	}{
		{agent.MomentSessionStart, m.event("SessionStart", nil)},
		{agent.MomentUserMessage, m.event("UserPromptSubmit", map[string]any{"prompt": "and the tests?"})},
		{agent.MomentAction, m.event("PostToolBatch", nil)},
		{agent.MomentTurnEnd, m.event("Stop", map[string]any{"last_assistant_message": "Because they have no crop."})},
		{agent.MomentSessionEnd, m.event("SessionEnd", nil)},
	} {
		b.Run(string(moment.name), func(b *testing.B) {
			for b.Loop() {
				m.run(moment.name, moment.input)
			}
		})
	}
}
