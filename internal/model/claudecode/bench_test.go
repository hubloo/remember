package claudecode_test

import (
	"testing"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

// BenchmarkFakeClaude measures a call of the fake claude: the cost of a process and of the folder
// of the call, with neither claude nor an API behind them.
func BenchmarkFakeClaude(b *testing.B) {
	f := newFakeClaude(b)
	f.succeed("pong", model.Usage{})
	m := newModel(b, f, haiku, secrettest.NewFake(nil), serverEnv(b))
	for b.Loop() {
		if _, err := m.Complete(b.Context(), model.Request{Prompt: "ping"}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkInstalledClaude measures a call of the installed claude, its API answering at once: the
// cost of starting claude, which every call pays.
func BenchmarkInstalledClaude(b *testing.B) {
	m := installed(b, &messages{}, newAccount(b))
	for b.Loop() {
		if _, err := m.Complete(b.Context(), model.Request{Prompt: "ping"}); err != nil {
			b.Fatal(err)
		}
	}
}
