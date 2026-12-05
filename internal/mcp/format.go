package mcp

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// searchLimit is the most lines a search answers: enough to choose from, few enough to cost the
	// agent little.
	searchLimit = 10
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

// ref is an identifier as the agent reads and writes it.
func ref(id ID) string {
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
		return ref(item.ID)
	}
	return fmt.Sprintf("%s (%s)", ref(item.ID), strings.Join(parts, " · "))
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

// hitLines answers a search: one line per hit, at most searchLimit.
func hitLines(hits []Hit) string {
	lines := make([]string, 0, min(len(hits), searchLimit))
	for _, hit := range hits[:min(len(hits), searchLimit)] {
		lines = append(lines, strings.TrimSpace(head(hit.Item)+" "+clip(oneLine(hit.Line), lineLimit)))
	}
	return strings.Join(lines, "\n")
}

// nothingFound answers a search that found nothing where the query looked.
func nothingFound(q Query) string {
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

// unknownProject answers a search in a project the memory does not know, when the memory could not
// say which ones it knows.
func unknownProject(name string) string {
	return fmt.Sprintf("no project named %q", name)
}

// knownProjects answers a search in a project the memory does not know with the ones it knows, at
// most knownLimit of them.
func knownProjects(name string, known []string) string {
	switch {
	case len(known) == 0:
		return unknownProject(name) + "; the memory knows no project yet"
	case len(known) > knownLimit:
		return fmt.Sprintf("%s; the projects the memory knows: %s, and %d more",
			unknownProject(name), strings.Join(known[:knownLimit], ", "), len(known)-knownLimit)
	default:
		return unknownProject(name) + "; the projects the memory knows: " + strings.Join(known, ", ")
	}
}

// entries answers a get: the entry of each identifier, in the order the agent asked them, or what
// the memory did not find, each apart from the next by a line "---", since an entry may hold blank
// lines of its own.
func entries(ids []ID, found []Entry) string {
	byID := make(map[ID]Entry, len(found))
	for _, e := range found {
		byID[e.ID] = e
	}
	blocks := make([]string, 0, len(ids))
	for _, id := range ids {
		e, ok := byID[id]
		if !ok {
			blocks = append(blocks, ref(id)+" not found")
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
		more = append(more, "replaced by "+ref(e.ReplacedBy))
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

// remembered answers what the memory did with a fact: "new #95001", "already known as #1204",
// followed by ", replaces #12" when one stopped holding.
func remembered(r Remembered) string {
	answer := "new " + ref(r.ID)
	if r.Known {
		answer = "already known as " + ref(r.ID)
	}
	if r.Replaced != 0 {
		answer += ", replaces " + ref(r.Replaced)
	}
	return answer
}

// forgotten answers a forget.
func forgotten(id ID) string {
	return "forgotten " + ref(id)
}
