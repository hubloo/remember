package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/agent"
)

// line is the part of a line of a transcript the turn is read from. Every line is a JSON object
// whose type names its kind; the conversation is in its user and assistant lines, the others are
// the bookkeeping of Claude Code.
type line struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	Timestamp string `json:"timestamp"`
	// IsSidechain marks the work of a sub-agent, IsMeta the context Claude Code adds on its own,
	// IsCompactSummary the summary that replaces the conversation after a compaction.
	IsSidechain               bool    `json:"isSidechain"`
	IsMeta                    bool    `json:"isMeta"`
	IsCompactSummary          bool    `json:"isCompactSummary"`
	IsVisibleInTranscriptOnly bool    `json:"isVisibleInTranscriptOnly"`
	IsAPIErrorMessage         bool    `json:"isApiErrorMessage"`
	Message                   message `json:"message"`
}

// message is a message of the Messages API: its content is a string or a list of blocks.
type message struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

// block is a block of the content of a message; what it holds depends on its type.
type block struct {
	Type string `json:"type"`
	// Text is the text of a text block.
	Text string `json:"text"`
	// ID, Name and Input are those of a tool_use block.
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// ToolUseID, Content and IsError are those of a tool_result block, whose content is a string
	// or a list of blocks.
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// synthetic is the model of the messages Claude Code writes itself, such as an error of the API.
const synthetic = "<synthetic>"

// notPrompts open the text of the user lines that start no turn: what a local command printed,
// the shell commands the user ran on their own and their output, and the notice of an interrupted
// request.
var notPrompts = []string{
	"<local-command-stdout>", "<local-command-stderr>", "<local-command-caveat>",
	"<bash-input>", "<bash-stdout>", "<bash-stderr>",
	"[Request interrupted by user",
}

// changing are the tools that change files, and the key of their input that names the file.
var changing = map[string]string{
	"Edit":         "file_path",
	"MultiEdit":    "file_path",
	"Write":        "file_path",
	"NotebookEdit": "notebook_path",
}

func parseLine(data []byte) (line, bool) {
	var l line
	if json.Unmarshal(data, &l) != nil || l.Type == "" || l.IsSidechain {
		return line{}, false
	}
	return l, true
}

func (l line) blocks() []block {
	var blocks []block
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return nil
	}
	return blocks
}

func (l line) time() (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	return at.UTC(), err == nil
}

// prompt returns the message of a line that starts a turn: what the user wrote, a command they
// ran, or what Claude Code told the model when it started a turn on its own. A line that only
// carries the results of tools, or the context Claude Code adds, starts none.
func (l line) prompt() (string, bool) {
	if l.Type != "user" || l.IsMeta || l.IsCompactSummary || l.IsVisibleInTranscriptOnly {
		return "", false
	}
	var text string
	content := false
	if json.Unmarshal(l.Message.Content, &text) == nil {
		content = strings.TrimSpace(text) != ""
	} else {
		var parts []string
		for _, b := range l.blocks() {
			switch b.Type {
			case "tool_result":
				return "", false
			case "text":
				parts = append(parts, b.Text)
				content = content || strings.TrimSpace(b.Text) != ""
			case "image", "document":
				content = true
			}
		}
		text = strings.Join(parts, "\n")
	}
	text = strings.TrimSpace(text)
	for _, prefix := range notPrompts {
		if strings.HasPrefix(text, prefix) {
			return "", false
		}
	}
	if command, ok := slashCommand(text); ok {
		return command, true
	}
	return text, content
}

// slashCommand reads a command the user ran, which Claude Code writes in tags: /name and its
// arguments.
func slashCommand(text string) (string, bool) {
	if !strings.HasPrefix(text, "<command-") {
		return "", false
	}
	name, ok := between(text, "<command-name>", "</command-name>")
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	args, _ := between(text, "<command-args>", "</command-args>")
	return strings.TrimSpace(name + " " + args), true
}

func between(text, open, closing string) (string, bool) {
	_, after, ok := strings.Cut(text, open)
	if !ok {
		return "", false
	}
	inside, _, ok := strings.Cut(after, closing)
	return strings.TrimSpace(inside), ok
}

func (c *claudeCode) LastTurn(ctx context.Context, event agent.Event) (agent.Turn, error) {
	r, err := openBackward(event.Transcript)
	if err != nil {
		return agent.Turn{}, err
	}
	defer r.close()
	var last lastTurn
	for n := 0; !last.done; n++ {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return agent.Turn{}, fmt.Errorf("read the transcript: %w", err)
			}
		}
		data, ok, err := r.next()
		if err != nil {
			return agent.Turn{}, err
		}
		if !ok {
			break
		}
		if l, ok := parseLine(data); ok {
			last.add(l)
		}
	}
	if last.start == nil {
		return agent.Turn{}, fmt.Errorf("%w: %s", agent.ErrNoTurn, event.Transcript)
	}
	slices.Reverse(last.lines)
	turn := build(*last.start, last.lines)
	turn.Message, turn.Previous = last.message, last.previous
	if event.Answer != "" {
		turn.Answer = event.Answer
	}
	return turn, nil
}

// lastTurn gathers the last turn of a transcript from its lines, read from the end.
type lastTurn struct {
	// lines are those after the message that started the turn, the last first.
	lines             []line
	start             *line
	message, previous string
	// replied says whether the agent answered the message before the one read last: a command that
	// only changed a setting, or a message the user took back at once, started no turn.
	replied, done bool
}

func (t *lastTurn) add(l line) {
	text, isPrompt := l.prompt()
	switch {
	case t.start == nil && isPrompt:
		t.start, t.message = &l, text
	case t.start == nil:
		t.lines = append(t.lines, l)
	case isPrompt && t.replied:
		t.previous, t.done = text, true
	case isPrompt:
		// It started no turn: the message before may have.
	case l.reply():
		t.replied = true
	}
}

// reply says whether a line is the model's: not one Claude Code wrote for it, such as an error of
// the API.
func (l line) reply() bool {
	return l.Type == "assistant" && !l.IsAPIErrorMessage && l.Message.Model != synthetic
}

// build reads the actions, the answer, the files and the times of a turn from its lines, in their
// order.
func build(start line, lines []line) agent.Turn {
	turn := agent.Turn{ID: start.UUID}
	turn.Start, _ = start.time()
	turn.End = turn.Start
	calls := map[string]int{}
	var answer []string
	for _, l := range lines {
		if at, ok := l.time(); ok && at.After(turn.End) {
			turn.End = at
		}
		switch {
		case l.reply():
			for _, b := range l.blocks() {
				switch b.Type {
				case "text":
					answer = append(answer, b.Text)
				case "tool_use":
					// A text before a tool call says what the agent is about to do: the answer is
					// what it writes after its last one.
					answer = nil
					calls[b.ID] = len(turn.Actions)
					turn.Actions = append(turn.Actions, agent.Action{Tool: b.Name, Input: compact(b.Input)})
				}
			}
		case l.Type == "user" && !l.IsMeta && !l.IsCompactSummary:
			for _, b := range l.blocks() {
				i, ok := calls[b.ToolUseID]
				if b.Type != "tool_result" || !ok {
					continue
				}
				turn.Actions[i].Output = resultText(b.Content)
				turn.Actions[i].Failed = b.IsError
			}
		}
	}
	turn.Answer = strings.TrimSpace(strings.Join(answer, "\n\n"))
	turn.Files = changed(turn.Actions)
	return turn
}

// changed returns the files the actions that did not fail changed, in the order of their first
// change.
func changed(actions []agent.Action) []string {
	var files []string
	for _, a := range actions {
		key, ok := changing[a.Tool]
		if !ok || a.Failed {
			continue
		}
		var input map[string]json.RawMessage
		if json.Unmarshal([]byte(a.Input), &input) != nil {
			continue
		}
		var file string
		if json.Unmarshal(input[key], &file) != nil || file == "" || slices.Contains(files, file) {
			continue
		}
		files = append(files, file)
	}
	return files
}

// resultText returns the text of the result of a tool: its string, or its text blocks; the images
// it holds are left out.
func resultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []block
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// compact writes the input of a tool as compact JSON; empty for none.
func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return ""
	}
	return b.String()
}
