package mcp

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// SearchLimit is the most lines a search answers: enough to choose from, few enough to cost the
// agent little.
const SearchLimit = 10

const (
	// lineLimit is the most runes of the line of a hit, for the same reason.
	lineLimit = 200
	// knownLimit is the most projects an answer names, for a person with many.
	knownLimit = 20
)

// String is the place as a line shows it: the project, "org <name>", or "user".
func (p Place) String() string {
	switch p.Level {
	case LevelProject:
		return p.Name
	case LevelOrganization:
		return strings.TrimSpace("org " + p.Name)
	case LevelUser:
		return "user"
	}
	return p.Name
}

// Ref is an identifier as the agent reads and writes it: #1204.
func Ref(id ID) string {
	return "#" + strconv.FormatInt(int64(id), 10)
}

// head reads "#1204 (fact · remember · 2026-11-30)", then the notes in more, leaving out what the
// memory did not say.
func head(item Item, more ...string) string {
	var parts []string
	for _, part := range append([]string{item.Kind, item.Place.String(), date(item.Date)}, more...) {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return Ref(item.ID)
	}
	return fmt.Sprintf("%s (%s)", Ref(item.ID), strings.Join(parts, " · "))
}

func date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

// oneLine keeps a line to one line, whatever the memory wrote.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// clip cuts s to limit runes, on a rune boundary, the last of them "…" when it cut.
func clip(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return strings.TrimRightFunc(string([]rune(s)[:limit-1]), unicode.IsSpace) + "…"
}

// HitLines answers a search: one line per hit, at most SearchLimit.
func HitLines(hits []Hit) string {
	lines := make([]string, 0, min(len(hits), SearchLimit))
	for _, hit := range hits[:min(len(hits), SearchLimit)] {
		lines = append(lines, strings.TrimSpace(head(hit.Item)+" "+clip(oneLine(hit.Line), lineLimit)))
	}
	return strings.Join(lines, "\n")
}

// NothingFound answers a search that found nothing where the query looked.
func NothingFound(q Query) string {
	switch {
	case q.In == AllProjects:
		return "nothing found in any project; try other words"
	case q.In != "":
		return fmt.Sprintf(`nothing found in %s; try other words, or project "all"`, q.In)
	case q.Project.IsZero():
		return `nothing found; try other words, or project "all"`
	default:
		return `nothing found in this project; try other words, or project "all"`
	}
}

// UnknownProject answers a search in a project the memory does not know, when the memory could not
// say which ones it knows.
func UnknownProject(name string) string {
	return fmt.Sprintf("no project named %q", name)
}

// KnownProjects answers a search in a project the memory does not know with the ones it knows, at
// most knownLimit of them.
func KnownProjects(name string, known []string) string {
	switch {
	case len(known) == 0:
		return UnknownProject(name) + "; the memory knows no project yet"
	case len(known) > knownLimit:
		return fmt.Sprintf("%s; the projects the memory knows: %s, and %d more",
			UnknownProject(name), strings.Join(known[:knownLimit], ", "), len(known)-knownLimit)
	default:
		return UnknownProject(name) + "; the projects the memory knows: " + strings.Join(known, ", ")
	}
}

// Entries answers a get: the entry of each identifier, in the order the agent asked them, or what
// the memory did not find, each apart from the next by a line "---", since an entry may hold blank
// lines of its own.
func Entries(ids []ID, found []Entry) string {
	byID := make(map[ID]Entry, len(found))
	for _, e := range found {
		byID[e.ID] = e
	}
	blocks := make([]string, 0, len(ids))
	for _, id := range ids {
		e, ok := byID[id]
		if !ok {
			blocks = append(blocks, Ref(id)+" not found")
			continue
		}
		blocks = append(blocks, entry(e))
	}
	return strings.Join(blocks, "\n---\n")
}

// entry reads its head, which says when a fact no longer holds, then its text and its why.
func entry(e Entry) string {
	var more []string
	if e.ReplacedBy != 0 {
		more = append(more, "replaced by "+Ref(e.ReplacedBy))
	}
	lines := []string{head(e.Item, more...)}
	if text := strings.TrimSpace(e.Text); text != "" {
		lines = append(lines, text)
	}
	if why := strings.TrimSpace(e.Why); why != "" {
		lines = append(lines, "Why: "+why)
	}
	return strings.Join(lines, "\n")
}

// String answers what the memory did with a fact: "new #95001", "already known as #1204",
// followed by ", replaces #12" when one stopped holding.
func (r Remembered) String() string {
	answer := "new " + Ref(r.ID)
	if r.Known {
		answer = "already known as " + Ref(r.ID)
	}
	if r.Replaced != 0 {
		answer += ", replaces " + Ref(r.Replaced)
	}
	return answer
}

// NotAFact refuses a fact that replaces id, which the memory holds as kind, as Item.Kind reads it,
// something else than a fact: it says what id names, and that the statement is remembered without
// replaces.
func NotAFact(id ID, kind string) string {
	is, after := "not a fact", ""
	switch kind {
	case "entry":
		is = "a journal entry, not a fact"
	case "summary":
		is = "a session summary, not a fact"
	case "thread":
		is, after = "a thread, not a fact", "; a thread closes on its own at the end of a later session that finishes it"
	}
	return Ref(id) + " is " + is + ": only a fact can be replaced, and nothing was written. " +
		"Remember the statement without replaces" + after
}

// Forgotten answers a forget.
func Forgotten(id ID) string {
	return "forgotten " + Ref(id)
}
