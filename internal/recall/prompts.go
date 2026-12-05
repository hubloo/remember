package recall

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/search"
)

// rewriter is the system prompt of the rewriter (docs/memory.md), as the benchmark measured it:
// word for word, or the recall is no longer the one measured.
const rewriter = `You play the "query rewriter" of a memory system for coding agents. Input: the project, the
previous message, what the session did so far, and the message the user just sent to a coding agent
(often not in English). The memory holds an English journal of past sessions in that project: what
was done, decided, learned, what failed. Write the search queries that would find past knowledge
useful to the agent for THIS message: earlier decisions, pitfalls, how a component works, the state
of related work. Rules: 1 to 3 queries, in English, 2 to 6 words each, made of concrete terms
(component names, features, files, errors, tools), not generic words like "fix", "commit", "check".
If the message is self-contained and past knowledge would not help (e.g. "ok go", a pure yes/no, a
fully scripted routine), output an empty list. Answer: {"queries": ["…"]}`

// selector is the system prompt of the selector (docs/memory.md), as the benchmark measured it:
// word for word, or the recall is no longer the one measured.
const selector = `You play the "recall selector" of a memory system for coding agents.

Input: the project, the previous message, what the session did so far, the message the user just
sent to a coding agent (often not in English), and candidates: memory units from EARLIER sessions.

Goal: pass on what a senior engineer who took part in those earlier sessions would tell the agent
before it acts on THIS message. For each candidate, write down its takeaway for this message, then
keep it only if the takeaway is one of:
- a decision, rule or preference of the user that applies to what the message asks (how to merge,
  which domain, which tool, what not to do);
- a pitfall already met on the same thing;
- how the very component, setting or system the message is about works, or where it lives, when the
  agent would otherwise have to look it up or guess;
- the current state of the very work, setting or object the message asks about (already done,
  already configured, already decided, still broken).

Reject:
- candidates on the same topic that give nothing to act on for this message ("X was set up",
  "report documented", "infrastructure mapped");
- candidates about another component, device, feature, customer or repository with a similar name;
- anything the session itself already shows, or that is generic or obvious;
- a candidate an obviously newer one contradicts (prefer the most recent).

Pick 0 to 3 candidates. Most messages need nothing from the memory: two messages in three get no
pick. Keep a candidate only when the agent, without it, would likely do something wrong, slower, or
against what the user wants on THIS message; a candidate that is merely related, or that the agent
would not act on, is left out. The takeaway says what the agent must do, avoid or know for THIS
message; when you cannot write it so, leave the candidate out. When unsure, leave it out.

Answer: {"picks": [{"id": "<id>", "takeaway": "<the concrete sentence, max 20 words>"}]}`

// rewriterSchema is the schema of the answer of the rewriter: Queries queries at most.
var rewriterSchema = json.RawMessage(`{"type":"object","properties":{"queries":{"type":"array",` +
	`"items":{"type":"string"},"maxItems":` + strconv.Itoa(Queries) + `}},"required":["queries"],` +
	`"additionalProperties":false}`)

// selectorSchema is the schema of the answer of the selector: Picks picks at most, each an id and
// its takeaway.
var selectorSchema = json.RawMessage(`{"type":"object","properties":{"picks":{"type":"array",` +
	`"items":{"type":"object","properties":{"id":{"type":"string"},"takeaway":{"type":"string"}},` +
	`"required":["id","takeaway"],"additionalProperties":false},"maxItems":` + strconv.Itoa(Picks) +
	`}},"required":["picks"],"additionalProperties":false}`)

// situation is what both prompts read of a message, in the order they name it: the key of the
// project, empty for none; the last answer of the agent; the earlier messages of the user in the
// session, oldest first; the message.
type situation struct {
	Project         string   `json:"project"`
	PreviousMessage string   `json:"previous_message"`
	SessionSoFar    []string `json:"session_so_far"`
	Message         string   `json:"message"`
}

// situationOf returns the situation of m.
func situationOf(m Message) situation {
	return situation{
		Project:         m.Project.Key,
		PreviousMessage: m.Previous,
		// An empty list rather than null for none.
		SessionSoFar: append([]string{}, m.SessionSoFar...),
		Message:      m.Text,
	}
}

// selection is what the selector reads: the situation, then the candidates.
type selection struct {
	situation
	Candidates []candidate `json:"candidates"`
}

// textMax is how many characters of the text of a candidate the selector reads: what the record
// says beyond its first line, which alone leaves the selector keeping a record for its topic,
// while 8 candidates stay a short prompt.
const textMax = 600

// candidate is a record the selector sees: its id as a string, the day it was written and the
// start of the text the search reads, which holds its first line.
type candidate struct {
	ID   string `json:"id"`
	Date string `json:"date"`
	Text string `json:"text"`
}

// candidateOf returns what the selector sees of hit.
func candidateOf(hit search.Hit) candidate {
	return candidate{
		ID:   strconv.FormatInt(hit.ID, 10),
		Date: hit.CreatedAt.UTC().Format(time.DateOnly),
		Text: excerpt(hit.Text),
	}
}

// excerpt returns the first textMax characters of text, cut between two characters, then
// trimmed.
func excerpt(text string) string {
	n := 0
	for i := range text {
		if n == textMax {
			return strings.TrimSpace(text[:i])
		}
		n++
	}
	return strings.TrimSpace(text)
}

// prompt returns the prompt of v, as JSON, which keeps apart what the messages hold, whatever it
// is.
func prompt(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	// The messages are read by a model, not a browser: <, > and & stay as they are.
	enc.SetEscapeHTML(false)
	// Strings and lists of strings always encode.
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// rewritten is the answer of the rewriter.
type rewritten struct {
	Queries *[]string `json:"queries"`
}

// queriesOf returns the queries of the answer text of the rewriter, the blank ones left out, or
// an error wrapping model.ErrFailed when the answer does not follow its schema.
func queriesOf(text string) ([]string, error) {
	var answer rewritten
	if !decode(text, &answer) || answer.Queries == nil || len(*answer.Queries) > Queries {
		return nil, outsideSchema("rewriter")
	}
	var queries []string
	for _, q := range *answer.Queries {
		if q = strings.TrimSpace(q); q != "" {
			queries = append(queries, q)
		}
	}
	return queries, nil
}

// selected is the answer of the selector.
type selected struct {
	Picks *[]pick `json:"picks"`
}

// pick is a candidate the selector kept, with its takeaway.
type pick struct {
	ID       *string `json:"id"`
	Takeaway *string `json:"takeaway"`
}

// itemsOf returns the items the answer text of the selector picks among hits, in its order: a
// pick of an id it was not given, of an id picked already or without a takeaway is left out. An
// error wrapping model.ErrFailed when the answer does not follow its schema.
func itemsOf(text string, hits []search.Hit) ([]Item, error) {
	var answer selected
	if !decode(text, &answer) || answer.Picks == nil || len(*answer.Picks) > Picks {
		return nil, outsideSchema("selector")
	}
	given := make(map[string]search.Hit, len(hits))
	for _, hit := range hits {
		given[strconv.FormatInt(hit.ID, 10)] = hit
	}
	var items []Item
	for _, p := range *answer.Picks {
		if p.ID == nil || p.Takeaway == nil {
			return nil, outsideSchema("selector")
		}
		id, takeaway := strings.TrimSpace(*p.ID), strings.TrimSpace(*p.Takeaway)
		hit, ok := given[id]
		if !ok || takeaway == "" {
			continue
		}
		delete(given, id)
		items = append(items, Item{
			ID:        hit.ID,
			Kind:      hit.Kind,
			CreatedAt: hit.CreatedAt,
			FirstLine: hit.FirstLine,
			Takeaway:  takeaway,
		})
	}
	return items, nil
}

// outsideSchema is the error of an answer of the model of role that does not follow its schema: a
// failure of the model.
func outsideSchema(role string) error {
	return fmt.Errorf("%w: the answer of the %s does not follow its schema", model.ErrFailed, role)
}

// decode reads the one JSON value of text into v, and tells whether it could: a key v does not
// have, a value of another type or a second value is refused. Why it could not is left out, since
// the error of the decoder may quote the answer.
func decode(text string, v any) bool {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		return false
	}
	_, err := dec.Token()
	return errors.Is(err, io.EOF)
}
