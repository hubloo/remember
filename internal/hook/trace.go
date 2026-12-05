package hook

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// maxTurn is the most a trace takes, in JSON, under the 1 MiB of a turn the server takes: a turn
// over it would be refused, and lost.
const maxTurn = 1<<20 - 16<<10

// minAction is the least the input and the output of a tool are cut to before the actions of the
// middle of a turn too large are left out: what the tool was asked and how it ended.
const minAction = 128

// droppedText takes the place of a text of a turn the hook had no time to clean: a text leaves the
// machine clean, or not at all.
const droppedText = "[dropped a text the hook had no time to clean]"

// cleanTurn is a turn as the cleaner of capture queues it, its files relative to the root of its
// project, before it is cut to size.
type cleanTurn struct {
	message, previous, answer string
	actions                   []agent.Action
	files                     []string
	// dropped counts the texts the hook had no time to clean.
	dropped int
}

// limits are the sizes a trace is cut to: the budgets of the input and the output of each tool, and
// how many actions and files it keeps.
type limits struct {
	input, output, actions, files int
}

// trace returns the trace of turn, of the session of event working in p from the folder root, and
// how many of its texts it dropped: each text through the cleaner of capture within ctx, and
// within maxTurn, its actions cut harder rather than the turn lost. Its messages and its answer fit
// their budgets already, far below it.
func (h *Hooks) trace(ctx context.Context, event agent.Event, turn agent.Turn, p project.Project, root string) (*rememberv1.TurnTrace, int) {
	clean := h.clean(ctx, turn, event.Folder, root)
	l := limits{
		input: capture.DefaultInputBudget, output: capture.DefaultOutputBudget,
		actions: len(clean.actions), files: len(clean.files),
	}
	for {
		t := clean.cut(l)
		t.Agent, t.SessionId, t.TurnIndex, t.Project = h.agent.Name(), event.SessionID, index(turn.Index), refOf(p)
		if !turn.Start.IsZero() {
			t.StartedAt = timestamppb.New(turn.Start)
		}
		end := turn.End
		if end.IsZero() {
			// A turn whose transcript tells no time ended when its hook read it.
			end = h.now()
		}
		t.EndedAt = timestamppb.New(end)
		if size(t) <= maxTurn || !l.harden(t) {
			return t, clean.dropped
		}
	}
}

// clean passes every text of turn through the cleaner of capture, and keeps its files under root,
// relative to it, without the secrets the filter recognizes. The cleaner reads each text whole
// before it cuts it: what tells a secret may lie anywhere in a text, as the kind of a Secret after
// its data, or a command that prints secrets amid a long input, and a cut made before would hide
// it. It cleans the names of the tools and of the files, then the texts, one after the other
// within ctx, the budget of the hook, which the agent kills past its time: once ctx is done, the
// name or the text being cleaned and those after it are dropped (droppedText), a file left out, so
// that the turn is queued without them rather than lost, and never with a text the filter did not
// see.
func (h *Hooks) clean(ctx context.Context, turn agent.Turn, folder, root string) cleanTurn {
	cleaner := capture.NewCleaner(h.filter, capture.Budgets{})
	var c cleanTurn
	drop := func(text string) string {
		if text == "" {
			return ""
		}
		c.dropped++
		return droppedText
	}
	text := func(clean func(string) string, text string) string {
		cleaned, ok := within(ctx, func() string { return clean(valid(text)) })
		if !ok {
			return drop(text)
		}
		return cleaned
	}
	// The names of the tools and of the files first: a few short words that say much of the turn,
	// cleaned before a long text spends the budget. The few names of the tools of a turn come back
	// at each of its actions.
	tools := map[string]string{}
	for _, a := range turn.Actions {
		if _, ok := tools[a.Tool]; ok {
			continue
		}
		tool, ok := within(ctx, func() string { return h.toolName(a.Tool) })
		if !ok {
			tool = drop(a.Tool)
		}
		tools[a.Tool] = tool
	}
	for _, file := range turn.Files {
		rel, ok := relative(root, folder, file)
		if !ok {
			continue
		}
		// A file the hook has no time to clean the name of is left out.
		cleaned, ok := within(ctx, func() string { return h.filter.Redact(bound(h.filter, rel, capture.DefaultInputBudget)) })
		if !ok {
			c.dropped++
			continue
		}
		c.files = append(c.files, cleaned)
	}
	c.message = text(cleaner.Message, turn.Message)
	c.previous = text(cleaner.Answer, turn.PreviousAnswer)
	c.answer = text(cleaner.Answer, turn.Answer)
	for _, a := range turn.Actions {
		action, ok := within(ctx, func() agent.Action {
			input, output := cleaner.Action(valid(a.Input), valid(a.Output))
			return agent.Action{Input: input, Output: output}
		})
		if !ok {
			action = agent.Action{Input: drop(a.Input), Output: drop(a.Output)}
		}
		action.Tool, action.Failed = tools[a.Tool], a.Failed
		c.actions = append(c.actions, action)
	}
	return c
}

// toolName returns the name of a tool without the secrets the filter recognizes in it, in each of
// its parts as well: those an agent joins with two underscores, mcp__<server>__<tool> for a tool
// of an MCP server, read as one word by the boundaries of a pattern.
func (h *Hooks) toolName(name string) string {
	parts := strings.Split(bound(h.filter, name, capture.DefaultInputBudget), "__")
	for i, part := range parts {
		parts[i] = h.filter.Redact(part)
	}
	return h.filter.Redact(strings.Join(parts, "__"))
}

// outcome is how the work within runs ends: what it returns, or what it panicked with.
type outcome[T any] struct {
	value     T
	recovered any
}

// within returns what work returns, or false when ctx is done before work ends, or starts: the
// hook goes on without it then, and work runs on in the background until the hook exits, what it
// returns lost. A panic of work is the hook's.
func within[T any](ctx context.Context, work func() T) (T, bool) {
	var zero T
	if ctx.Err() != nil {
		return zero, false
	}
	done := make(chan outcome[T], 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- outcome[T]{recovered: recovered}
			}
		}()
		done <- outcome[T]{value: work()}
	}()
	select {
	case o := <-done:
		if o.recovered != nil {
			panic(o.recovered)
		}
		return o.value, true
	case <-ctx.Done():
		return zero, false
	}
}

// cut returns the trace of c within l: its texts are clean already, and cutting them further needs
// no second look for secrets.
func (c cleanTurn) cut(l limits) *rememberv1.TurnTrace {
	t := &rememberv1.TurnTrace{
		UserMessage:     c.message,
		PreviousMessage: c.previous,
		Answer:          c.answer,
		FilesTouched:    ends(c.files, l.files),
	}
	cleaner := capture.NewCleaner(cleaned{}, capture.Budgets{Input: l.input, Output: l.output})
	for _, a := range ends(c.actions, l.actions) {
		input, output := cleaner.Action(a.Input, a.Output)
		t.Actions = append(t.Actions, &rememberv1.Action{Tool: a.Tool, Input: input, Output: output, Failed: a.Failed})
	}
	return t
}

// harden takes l a step further on the part of t that weighs most and can be cut further, the
// actions or the files, and says whether one could.
func (l *limits) harden(t *rememberv1.TurnTrace) bool {
	actions, files := 0, 0
	for _, a := range t.GetActions() {
		actions += len(a.GetTool()) + len(a.GetInput()) + len(a.GetOutput())
	}
	for _, f := range t.GetFilesTouched() {
		files += len(f)
	}
	if files > actions && l.cutFiles() {
		return true
	}
	return l.cutActions() || l.cutFiles()
}

// cutActions cuts the inputs and outputs of the tools further, then their count, and says whether
// it could.
func (l *limits) cutActions() bool {
	switch {
	case l.input > minAction || l.output > minAction:
		l.input, l.output = max(l.input/2, minAction), max(l.output/2, minAction)
	case l.actions > 0:
		l.actions /= 2
	default:
		return false
	}
	return true
}

// cutFiles keeps half the files, and says whether it could.
func (l *limits) cutFiles() bool {
	if l.files == 0 {
		return false
	}
	l.files /= 2
	return true
}

// ends returns the first and the last of s, n in all, those of the middle left out.
func ends[T any](s []T, n int) []T {
	if len(s) <= n {
		return s
	}
	head := (n + 1) / 2
	return append(append([]T{}, s[:head]...), s[len(s)-(n-head):]...)
}

// root returns the folder a session working in folder writes its files relative to: the top of the
// checkout folder is in, the folder itself outside any. The home folder is no checkout of the
// folders under it, as no project is (project.Identifier).
func root(folder, home string) string {
	for dir := folder; ; {
		if dir == home {
			return folder
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return folder
		}
		dir = parent
	}
}

// relative returns file relative to root, a file the agent named from folder; false for a file
// outside root, which reads differently on every machine.
func relative(root, folder, file string) (string, bool) {
	if file == "" || root == "" {
		return "", false
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(folder, file)
	}
	if rel, ok := under(root, file); ok {
		return rel, true
	}
	// A folder reached through a link, such as /tmp on macOS, names its files either way.
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(file))
	if err != nil {
		return "", false
	}
	return under(realRoot, filepath.Join(realDir, filepath.Base(file)))
}

// under returns path relative to root, false when it is not under it.
func under(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
