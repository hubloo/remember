package recall

import (
	"encoding/json"
	"strconv"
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

Pick 0 to 3 candidates. Zero is fine when nothing passes; when unsure, leave it out.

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
