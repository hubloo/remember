package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	if raw := bytes.TrimSpace(l.Message.Content); len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &text) != nil {
			return "", false
		}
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
	if event.Moment == agent.MomentUserMessage {
		return startedTurn(ctx, event)
	}
	read := reading{open: true}
	if err := readBackward(ctx, event.Transcript, read.add); err != nil {
		return agent.Turn{}, err
	}
	if read.start == nil {
		return agent.Turn{}, fmt.Errorf("%w: %s", agent.ErrNoTurn, event.Transcript)
	}
	slices.Reverse(read.lines)
	turn := build(*read.start, read.lines)
	turn.Message = read.message
	read.before.fill(&turn)
	if event.Answer != "" {
		turn.Answer = event.Answer
	}
	return turn, nil
}

// startedTurn reads the turn a message of the user starts from the turns before it: the
// transcript holds the message without an answer, or not yet, and a session has no transcript
// before its first message.
func startedTurn(ctx context.Context, event agent.Event) (agent.Turn, error) {
	var b before
	if err := readBackward(ctx, event.Transcript, b.add); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return agent.Turn{}, err
	}
	turn := agent.Turn{Message: event.Message}
	b.fill(&turn)
	return turn, nil
}

// readBackward gives each line of a transcript to add, the last first. It reads the whole
// transcript, since the place of a turn counts the turns before it.
func readBackward(ctx context.Context, path string, add func(data []byte)) error {
	r, err := openBackward(path)
	if err != nil {
		return err
	}
	defer r.close()
	for n := 0; ; n++ {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("read the transcript: %w", err)
			}
		}
		data, ok, err := r.next()
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		add(data)
	}
}

// results says, without reading it, whether a line carries the results of tools, which make most
// of a transcript and start no turn: Claude Code writes its lines without spaces. A line of the
// agent is read whatever its tools were given.
func results(data []byte) bool {
	return bytes.Contains(data, []byte(`"type":"tool_result"`)) && !bytes.Contains(data, []byte(`"role":"assistant"`))
}

// reading gathers the last turn of a transcript from its lines, read from the end: the lines after
// the message that started it, then the turns before it.
type reading struct {
	// open says whether the message that started the turn is still to read.
	open    bool
	start   *line
	message string
	// lines are those after the message, the last first.
	lines  []line
	before before
}

func (r *reading) add(data []byte) {
	if !r.open {
		r.before.add(data)
		return
	}
	l, ok := parseLine(data)
	if !ok {
		return
	}
	if text, ok := l.prompt(); ok {
		r.start, r.message, r.open = &l, text, false
		return
	}
	r.lines = append(r.lines, l)
}

// before gathers the turns before a message from the lines before it, read from the end.
type before struct {
	// turns counts them, and messages are the messages that started the last ones, the last first.
	turns    int
	messages []string
	// answer is the text of the last answer of the agent, its last part first; answered says it is
	// whole, since a tool call or a message came before it.
	answer   []string
	answered bool
	// replied says whether the agent answered the message after the line read last: a command that
	// only changed a setting, or a message the user took back at once, started no turn.
	replied bool
}

func (b *before) add(data []byte) {
	if results(data) {
		return
	}
	l, ok := parseLine(data)
	if !ok {
		return
	}
	text, isPrompt := l.prompt()
	switch {
	case isPrompt && b.replied:
		b.turns++
		if len(b.messages) < agent.MaxEarlier {
			b.messages = append(b.messages, text)
		}
		b.replied, b.answered = false, true
	case isPrompt:
		// It started no turn: the message before may have.
	case l.reply():
		b.replied = true
		b.collect(l)
	}
}

// collect adds the text of a reply of the agent to its last answer, back to its last tool call.
func (b *before) collect(l line) {
	if b.answered {
		return
	}
	blocks := l.blocks()
	for i := len(blocks) - 1; i >= 0 && !b.answered; i-- {
		switch blocks[i].Type {
		case "text":
			b.answer = append(b.answer, blocks[i].Text)
		case "tool_use":
			b.answered = true
		}
	}
}

// fill gives a turn what came before it: its place, the messages before and the last answer.
func (b *before) fill(turn *agent.Turn) {
	turn.Index = b.turns + 1
	if len(b.messages) > 0 {
		turn.Previous = b.messages[0]
		turn.Earlier = slices.Clone(b.messages)
		slices.Reverse(turn.Earlier)
	}
	answer := slices.Clone(b.answer)
	slices.Reverse(answer)
	turn.PreviousAnswer = strings.TrimSpace(strings.Join(answer, "\n\n"))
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
