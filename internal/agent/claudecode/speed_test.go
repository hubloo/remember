package claudecode_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/agent/claudecode"
)

// written is a line of a transcript with its fields in the order Claude Code writes them.
type written struct {
	ParentUUID  string `json:"parentUuid"`
	IsSidechain bool   `json:"isSidechain"`
	UserType    string `json:"userType"`
	CWD         string `json:"cwd"`
	SessionID   string `json:"sessionId"`
	Version     string `json:"version"`
	Message     any    `json:"message,omitempty"`
	Attachment  any    `json:"attachment,omitempty"`
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	Timestamp   string `json:"timestamp"`
}

// asked and answered are the messages of the user and of the agent, their fields in the order
// Claude Code writes them.
type (
	asked struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	answered struct {
		Model   string `json:"model"`
		ID      string `json:"id"`
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
)

// session writes a made-up transcript of turns turns, each of a message, ten tool calls with
// their results and an answer, among the bookkeeping of Claude Code: about 150 KB a turn.
func session(b *testing.B, turns int) string {
	b.Helper()
	path := filepath.Join(b.TempDir(), "session.jsonl")
	file, err := os.Create(path)
	require.NoError(b, err)
	w := bufio.NewWriterSize(file, 1<<20)
	at := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	n := 0
	write := func(kind string, message, attachment any) {
		n++
		data, err := json.Marshal(written{
			ParentUUID: fmt.Sprintf("u%d", n-1), UserType: "external", CWD: "/work/garden", SessionID: "s1", Version: "2.1.336",
			Message: message, Attachment: attachment, Type: kind, UUID: fmt.Sprintf("u%d", n), Timestamp: at.Add(time.Duration(n) * time.Second).Format(time.RFC3339Nano),
		})
		require.NoError(b, err)
		_, _ = w.Write(append(data, '\n'))
	}
	soil := strings.Repeat("func plant(row int) { /* \"seeds\" */ }\n", 300)
	for i := range turns {
		write("user", asked{Role: "user", Content: fmt.Sprintf("Plant row %d.", i)}, nil)
		write("attachment", nil, map[string]any{"type": "prompt_snapshot", "systemPrompt": []string{strings.Repeat("You plant rows. ", 1000)}})
		for j := range 10 {
			id := fmt.Sprintf("toolu_%d_%d", i, j)
			write("assistant", answered{Model: "claude-opus-5", ID: "msg", Type: "message", Role: "assistant", Content: []map[string]any{
				{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": "/work/garden/plant.go"}},
			}}, nil)
			write("user", asked{Role: "user", Content: []map[string]any{
				{"tool_use_id": id, "type": "tool_result", "content": soil},
			}}, nil)
		}
		write("assistant", answered{Model: "claude-opus-5", ID: "msg", Type: "message", Role: "assistant", Content: []map[string]any{
			{"type": "text", "text": fmt.Sprintf("Row %d planted.", i)},
		}}, nil)
		write("system", nil, nil)
	}
	require.NoError(b, w.Flush())
	require.NoError(b, file.Close())
	return path
}

// BenchmarkALongSession reads a session of 300 MB at a message of the user and at the end of a
// turn. Run it without the race detector:
// colony run test:package -- -race=false -run '^$' -bench ALongSession ./internal/agent/claudecode
func BenchmarkALongSession(b *testing.B) {
	path := session(b, 2150)
	info, err := os.Stat(path)
	require.NoError(b, err)
	b.Logf("a transcript of %d MB", info.Size()>>20)
	cc := claudecode.New(agent.Folders{})
	for _, moment := range []agent.Moment{agent.MomentUserMessage, agent.MomentTurnEnd} {
		b.Run(string(moment), func(b *testing.B) {
			for b.Loop() {
				turn, err := cc.LastTurn(b.Context(), agent.Event{Moment: moment, Transcript: path, Message: "Water them."})
				require.NoError(b, err)
				require.Positive(b, turn.Index)
			}
		})
	}
}
