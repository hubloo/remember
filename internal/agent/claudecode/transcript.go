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
	"unicode"
	"unicode/utf8"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
)

const (
	// maxText is the most of an input, an output, a message or an answer a turn keeps: well above
	// the 1 MiB a whole turn may hold, which the trace trims it to.
	maxText = 2 << 20
	// maxKept is the most of the inputs and outputs of its actions a turn keeps in all: the earlier
	// actions of a turn past it keep their tool alone.
	maxKept = 32 << 20
	// cutReach is how far back a cut goes to end at a line, before it ends at a blank (cut).
	cutReach = 4 << 10
)

// cutOutput takes the place of the output of a tool whose input a turn keeps only in part.
const cutOutput = "[dropped the output of a tool whose input was cut]"

// head is what a line of a transcript says of itself, read without decoding its message. Every
// line is an object whose type names its kind: the conversation is in its user and assistant
// lines, the others are the bookkeeping of Claude Code.
type head struct {
	Type, UUID, Timestamp string
	// PromptID identifies the message of the user a line belongs to, which the hooks of its turn
	// are given as their prompt_id.
	PromptID string
	// Sidechain marks the work of a sub-agent, Meta the context Claude Code adds on its own,
	// CompactSummary the summary that replaces the conversation after a compaction, TranscriptOnly
	// a line the model never reads, APIError the error of the API Claude Code writes as an answer.
	Sidechain, Meta, CompactSummary, TranscriptOnly, APIError bool
	// message is the message of the line, as written: a message of the Messages API, whose content
	// is a string or a list of blocks.
	message []byte
}

func readHead(data []byte) (head, bool) {
	var h head
	ok := members(data, func(key, value []byte) {
		switch string(key) {
		case "type":
			h.Type = stringOf(value)
		case "uuid":
			h.UUID = stringOf(value)
		case "promptId":
			h.PromptID = stringOf(value)
		case "timestamp":
			h.Timestamp = stringOf(value)
		case "isSidechain":
			h.Sidechain = string(value) == "true"
		case "isMeta":
			h.Meta = string(value) == "true"
		case "isCompactSummary":
			h.CompactSummary = string(value) == "true"
		case "isVisibleInTranscriptOnly":
			h.TranscriptOnly = string(value) == "true"
		case "isApiErrorMessage":
			h.APIError = string(value) == "true"
		case "message":
			h.message = value
		}
	})
	if !ok || h.Type == "" || h.Sidechain {
		return head{}, false
	}
	return h, true
}

func (h head) content() []byte {
	return field(h.message, "content")
}

func (h head) time() (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, h.Timestamp)
	return at.UTC(), err == nil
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

func blocksOf(content []byte) []block {
	var blocks []block
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	return blocks
}

// synthetic is the model of the messages Claude Code writes itself, such as an error of the API.
const synthetic = "<synthetic>"

// notPrompts open the text of the user lines that start no turn: what a local command printed,
// and the shell commands the user ran on their own and their output.
var notPrompts = []string{
	"<local-command-stdout>", "<local-command-stderr>", "<local-command-caveat>",
	"<bash-input>", "<bash-stdout>", "<bash-stderr>",
}

// interruption opens the notice Claude Code writes when the user interrupts the agent: it stands
// for the agent, which stopped there.
const interruption = "[Request interrupted by user"

// resultBlock is a block of the results of tools as Claude Code writes it, without spaces: the
// quotes of a text are escaped, so a line holds it only as a block.
var resultBlock = []byte(`"type":"tool_result"`)

// roleKey opens the role of the message of a line, the first a line writes: the fields before
// the message are its own, which hold no role.
var roleKey = []byte(`"role":"`)

// passed says, from its bytes alone, whether a line plays no part in the turns before the last
// one: a line of the user that only carries the results of tools, most of a transcript. A
// message of the user and a line of the agent are always read.
func passed(data []byte) bool {
	i := bytes.Index(data, roleKey)
	if i < 0 {
		return false
	}
	role := data[i+len(roleKey):]
	return bytes.HasPrefix(role, []byte(`user"`)) && bytes.Contains(role, resultBlock)
}

// changing are the tools that change files, and the key of their input that names the file.
var changing = map[string]string{
	"Edit":         "file_path",
	"MultiEdit":    "file_path",
	"Write":        "file_path",
	"NotebookEdit": "notebook_path",
}

// kind is what a line of a transcript is to its turns.
type kind int

const (
	// other is a line of the bookkeeping of Claude Code, or a line of the user that starts no turn.
	other kind = iota
	// asked is a message that may start a turn: what the user wrote, a command they ran, or what
	// Claude Code told the model when it started a turn on its own.
	asked
	// byAgent is a line of the agent: a reply, an error of the API, or the notice of an
	// interruption.
	byAgent
	// results carries the results of tools.
	results
)

// entry is a line of a transcript as its turns read it.
type entry struct {
	head
	kind kind
	// text is the message of a line that asks.
	text string
}

func readEntry(data []byte) (entry, bool) {
	h, ok := readHead(data)
	if !ok {
		return entry{}, false
	}
	e := entry{head: h}
	switch h.Type {
	case "assistant":
		e.kind = byAgent
	case "user":
		e.kind, e.text = h.user()
	}
	return e, true
}

// user reads a line of the user: a message, the results of tools, or a line that starts no turn,
// such as the context Claude Code adds.
func (h head) user() (kind, string) {
	if h.Meta || h.CompactSummary || h.TranscriptOnly {
		return other, ""
	}
	content := h.content()
	var text string
	filled := false
	switch {
	case len(content) > 0 && content[0] == '"':
		text = stringOf(content)
		filled = strings.TrimSpace(text) != ""
	case bytes.Contains(content, resultBlock):
		return results, ""
	default:
		var parts []string
		for _, b := range blocksOf(content) {
			switch b.Type {
			case "tool_result":
				return results, ""
			case "text":
				parts = append(parts, b.Text)
				filled = filled || strings.TrimSpace(b.Text) != ""
			case "image", "document":
				filled = true
			}
		}
		text = strings.Join(parts, "\n")
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, interruption) {
		return byAgent, ""
	}
	for _, prefix := range notPrompts {
		if strings.HasPrefix(text, prefix) {
			return other, ""
		}
	}
	if command, ok := slashCommand(text); ok {
		return asked, command
	}
	if !filled {
		return other, ""
	}
	return asked, text
}

// reply says whether a line is the model's: a line of the agent Claude Code did not write for it,
// such as an error of the API.
func (e entry) reply() bool {
	return e.kind == byAgent && e.Type == "assistant" && !e.APIError && stringOf(field(e.message, "model")) != synthetic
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
	err := readBackward(ctx, event.Transcript, read.add)
	switch {
	case errors.Is(err, fs.ErrNotExist) && event.Moment == agent.MomentSessionEnd:
		// A session ended before its first message has no transcript.
		return agent.Turn{}, fmt.Errorf("%w: %s", agent.ErrNoTurn, event.Transcript)
	case err != nil:
		return agent.Turn{}, err
	}
	if read.open {
		return agent.Turn{}, fmt.Errorf("%w: %s", agent.ErrNoTurn, event.Transcript)
	}
	turn := read.building.turn(read.start)
	read.before.fill(&turn)
	if event.Answer != "" {
		turn.Answer = cut(event.Answer, maxText)
	}
	return turn, nil
}

// startedTurn reads the turn a message of the user starts from the turns before it: the
// transcript holds the message without an answer, or not yet, and a session has no transcript
// before its first message. A message the user sends while the agent works joins the turn at
// work, whose id it carries: Claude Code gives it to the agent within that turn, and writes it as
// no message of its own.
func startedTurn(ctx context.Context, event agent.Event) (agent.Turn, error) {
	var b before
	found := false
	err := readBackward(ctx, event.Transcript, func(data []byte) {
		if passed(data) {
			return
		}
		e, ok := readEntry(data)
		switch {
		case !ok:
		case !found && e.kind == asked && event.TurnID != "" && e.PromptID == event.TurnID:
			// The turn starts at its message: what came after it is no turn before.
			b, found = before{}, true
		default:
			b.add(e)
		}
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return agent.Turn{}, err
	}
	turn := agent.Turn{ID: event.TurnID, Message: cut(event.Message, maxText)}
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

// reading gathers the last turn of a transcript from its lines, read from the end: the lines after
// the last message that took a place, then the turns before it.
type reading struct {
	// open says whether the message that started the turn is still to read.
	open     bool
	start    entry
	building building
	before   before
}

func (r *reading) add(data []byte) {
	if !r.open {
		r.before.read(data)
		return
	}
	e, ok := readEntry(data)
	switch {
	case !ok:
	case e.kind == asked && r.building.followed:
		r.start, r.open = e, false
	case e.kind == asked:
		// Nothing of the agent follows the message, which takes no place: a command that only ran
		// in Claude Code, or a message the user took back. What came after it is no turn.
		r.building = building{}
	default:
		r.building.add(e)
	}
}

// building gathers a turn from the lines after its message, read from the end. It keeps the text
// of each and nothing more, so that a turn of a long session holds what maxText and maxKept
// allow, however long its lines.
type building struct {
	// followed says whether anything of the agent came after the message.
	followed bool
	end      time.Time
	// actions are the tool calls of the turn, the last first, and results the results of those
	// not read yet, by the id of their call.
	actions []agent.Action
	results map[string]result
	// answer is the final text of the agent, its last part first; answered says it is whole, since
	// a tool call came before it.
	answer   []string
	answered bool
	// kept is what the inputs and outputs of the actions hold.
	kept int
}

// result is the result of a tool call.
type result struct {
	output string
	failed bool
}

func (b *building) add(e entry) {
	if at, ok := e.time(); ok && at.After(b.end) {
		b.end = at
	}
	if e.kind == byAgent {
		b.followed = true
	}
	switch {
	case e.kind == results:
		for _, r := range blocksOf(e.content()) {
			if r.Type != "tool_result" {
				continue
			}
			if b.results == nil {
				b.results = map[string]result{}
			}
			b.results[r.ToolUseID] = result{output: b.keep(resultText(r.Content)), failed: r.IsError}
		}
	case e.reply():
		blocks := blocksOf(e.content())
		for i := len(blocks) - 1; i >= 0; i-- {
			switch blocks[i].Type {
			case "text":
				// A text before a tool call says what the agent is about to do: the answer is what
				// it writes after its last one.
				if !b.answered {
					b.answer = append(b.answer, blocks[i].Text)
				}
			case "tool_use":
				b.answered = true
				r := b.results[blocks[i].ID]
				delete(b.results, blocks[i].ID)
				input := compact(blocks[i].Input)
				kept := b.keep(input)
				if len(kept) < len(input) {
					// What the cut left out of the input may say its output is secret, as a command
					// that prints a password at the end of a long one: the output goes with it, its
					// place given back to the actions before.
					b.kept -= len(r.output)
					r.output = cutOutput
				}
				b.actions = append(b.actions, agent.Action{Tool: blocks[i].Name, Input: kept, Output: r.output, Failed: r.failed})
			}
		}
	}
}

// keep returns what a turn keeps of an input or an output.
func (b *building) keep(text string) string {
	text = cut(text, min(maxText, maxKept-b.kept))
	b.kept += len(text)
	return text
}

// turn returns the turn the message of start started.
func (b *building) turn(start entry) agent.Turn {
	turn := agent.Turn{ID: start.PromptID, Message: cut(start.text, maxText)}
	if turn.ID == "" {
		turn.ID = start.UUID
	}
	turn.Start, _ = start.time()
	turn.End = turn.Start
	if b.end.After(turn.End) {
		turn.End = b.end
	}
	slices.Reverse(b.actions)
	turn.Actions = b.actions
	slices.Reverse(b.answer)
	turn.Answer = cut(strings.TrimSpace(strings.Join(b.answer, "\n\n")), maxText)
	turn.Files = changed(turn.Actions)
	return turn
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
	// followed says whether anything of the agent came after the message read last.
	followed bool
}

// read reads a line before the message.
func (b *before) read(data []byte) {
	if passed(data) {
		return
	}
	if e, ok := readEntry(data); ok {
		b.add(e)
	}
}

// add counts the messages that took a place: those anything of the agent follows. A command
// that only ran in Claude Code, which changed its model or compacted the conversation, takes
// none, nor a message the user took back before the agent replied.
func (b *before) add(e entry) {
	switch {
	case e.kind == asked && b.followed:
		b.turns++
		if len(b.messages) < agent.MaxEarlier {
			b.messages = append(b.messages, cut(e.text, maxText))
		}
		b.followed, b.answered = false, true
	case e.kind == asked:
		// It took no place: the message before may have.
	case e.kind == byAgent:
		b.followed = true
		if e.reply() {
			b.collect(e)
		}
	}
}

// collect adds the text of a reply of the agent to its last answer, back to its last tool call.
func (b *before) collect(e entry) {
	if b.answered {
		return
	}
	blocks := blocksOf(e.content())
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
	turn.PreviousAnswer = cut(strings.TrimSpace(strings.Join(answer, "\n\n")), maxText)
}

// cut returns the first n bytes of a text at most. It ends at the end of a line within cutReach of
// n, else at a blank, and drops a run without a blank whole: a cut through a word could leave the
// head of a token that the filter only recognizes whole, and send it. Nor does it keep the first
// line of a block, a private key, without its last (capture.ClosedHead).
func cut(text string, n int) string {
	if len(text) <= n {
		return text
	}
	end := 0
	if i := strings.LastIndexByte(text[max(n-cutReach, 0):n+1], '\n'); i >= 0 {
		end = max(n-cutReach, 0) + i
	} else if r, _ := utf8.DecodeRuneInString(text[n:]); unicode.IsSpace(r) {
		end = n
	} else {
		end = max(strings.LastIndexFunc(text[:n], unicode.IsSpace), 0)
	}
	return text[:capture.ClosedHead(text, end)]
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
	var parts []string
	for _, b := range blocksOf(raw) {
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
