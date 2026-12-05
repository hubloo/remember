package hook_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/hook"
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

// BenchmarkRecallFromAFarServer measures the message of the user and the first action of its turn,
// each a process of its own, against a server 50 ms away over TLS: each request takes a round
// trip, and the first of a connection two more for its handshakes. The budgets are the defaults,
// 300 ms for each call of the recall; it counts the recalls the first action delivers, from a
// server whose answers name the versions of its API, and from an older one, whose version a hook
// reads only for a call that failed:
//
//	colony run test:package -- ./internal/hook -run '^$' -bench FarServer
func BenchmarkRecallFromAFarServer(b *testing.B) {
	for _, older := range []bool{false, true} {
		b.Run(map[bool]string{false: "versions-named", true: "older-server"}[older], func(b *testing.B) {
			m := newMachine(b)
			m.parts.Budgets = hook.Budgets{}
			m.server.older = older
			m.server.slow(50*time.Millisecond, 100*time.Millisecond)
			var message, action time.Duration
			landed := 0
			for b.Loop() {
				m.server.answerRecall(uint32(m.turns+1), ready)
				began := time.Now()
				m.message("Why does the planner skip the beds?")
				message += time.Since(began)
				began = time.Now()
				if m.action() != "" {
					landed++
				}
				action += time.Since(began)
				m.answer("Because.")
			}
			b.ReportMetric(float64(message.Milliseconds())/float64(b.N), "message-ms/op")
			b.ReportMetric(float64(action.Milliseconds())/float64(b.N), "action-ms/op")
			b.ReportMetric(float64(landed)/float64(b.N), "landed/op")
		})
	}
}

// BenchmarkTurnEndOfHugeOutputs measures the end of a turn of 12 actions that each printed 2 MiB,
// the secrets of which the hook redacts whole before it cuts them:
//
//	colony run test:package -- ./internal/hook -run '^$' -bench HugeOutputs
func BenchmarkTurnEndOfHugeOutputs(b *testing.B) {
	m := newMachine(b)
	m.dumpLogs()
	m.answer("Dumped.")
	input := m.event("Stop", map[string]any{"last_assistant_message": "Dumped."})
	for b.Loop() {
		m.run(agent.MomentTurnEnd, input)
	}
}
