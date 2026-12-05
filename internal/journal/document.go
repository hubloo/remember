package journal

import (
	"strings"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// document returns the document of e in the index (docs/memory.md): its line names it, and the
// search reads its line, its why and its files.
func document(e Entry) search.Document {
	text := []string{e.Line}
	if e.Why != "" {
		text = append(text, e.Why)
	}
	if len(e.Files) > 0 {
		text = append(text, strings.Join(e.Files, " "))
	}
	return search.Document{
		ID:           e.ID,
		Kind:         store.KindJournalEntry,
		Project:      e.Project.Key,
		Organization: e.Project.Organization,
		Session:      e.Session,
		CreatedAt:    e.CreatedAt,
		Text:         strings.Join(text, "\n"),
		FirstLine:    e.Line,
		Live:         true,
	}
}

// record returns e as `get` reads it: of the project level in a project, of the user level
// outside any.
func record(e Entry) records.Record {
	level := records.LevelProject
	if e.Project.IsZero() {
		level = records.LevelUser
	}
	text := []string{e.Line}
	if e.Why != "" {
		text = append(text, "Why: "+e.Why)
	}
	text = append(text, "Genre: "+string(e.Genre))
	if len(e.Files) > 0 {
		text = append(text, "Files: "+strings.Join(e.Files, ", "))
	}
	return records.Record{
		ID:        e.ID,
		Kind:      store.KindJournalEntry,
		Level:     level,
		Project:   e.Project,
		CreatedAt: e.CreatedAt,
		Text:      strings.Join(text, "\n"),
	}
}

// text returns the fields of text of e, as forgetting keeps them and the rewrite reads them.
func text(e Entry) records.Text {
	return records.Text{
		ID:      e.ID,
		Kind:    store.KindJournalEntry,
		Session: e.Session,
		Fields:  map[string]string{records.FieldLine: e.Line, records.FieldWhy: e.Why},
	}
}
