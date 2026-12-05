package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
)

// The hard bounds of an entry, well over the 25 words the prompt asks of its line: an answer over
// them is refused, and one a little long kept, which asking again would not make shorter.
const (
	maxLineWords = 50
	maxLineBytes = 400
	maxWhyWords  = 80
	maxWhyBytes  = 600
)

// schema is the JSON schema of the answer of the journal writer: {"trivial": true}, or the entry.
// Neither shape is required by the schema, which a provider may not take as a choice of two; parse
// tells them apart.
var schema = func() json.RawMessage {
	s, err := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"trivial": map[string]any{"type": "boolean"},
			"genre":   map[string]any{"type": "string", "enum": records.Genres()},
			"line":    map[string]any{"type": "string", "maxLength": maxLineBytes},
			"why":     map[string]any{"type": "string", "maxLength": maxWhyBytes},
			"files":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"additionalProperties": false,
	})
	if err != nil {
		panic(fmt.Sprintf("journal: the schema of the answer: %v", err))
	}
	return s
}()

// answer is what the journal writer answers.
type answer struct {
	Trivial bool     `json:"trivial"`
	Genre   string   `json:"genre"`
	Line    string   `json:"line"`
	Why     string   `json:"why"`
	Files   []string `json:"files"`
}

// offSchema is the failure of an answer that does not follow its schema. It says what is wrong,
// never what the answer holds.
func offSchema(why string) error {
	return fmt.Errorf("%w: the answer of the journal writer does not follow its schema: %s", model.ErrFailed, why)
}

// parse reads the answer of the journal writer for t: the entry of its turn, its fields that come
// from the trace left to the caller, or false for a trivial turn. The files of the answer that t
// did not touch are left out.
func parse(text string, t Trace) (Entry, bool, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	var a answer
	if err := dec.Decode(&a); err != nil {
		return Entry{}, false, offSchema("it is not one JSON object of its fields")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Entry{}, false, offSchema("it is followed by more")
	}
	if a.Trivial {
		return Entry{}, false, nil
	}
	genre, err := records.ParseGenre(a.Genre)
	if err != nil {
		return Entry{}, false, offSchema("its genre is not one of an entry")
	}
	e := Entry{Genre: genre, Line: oneLine(a.Line), Why: oneLine(a.Why)}
	switch {
	case e.Line == "":
		return Entry{}, false, offSchema("it has no line")
	case e.Why == "":
		return Entry{}, false, offSchema("it has no why")
	case len(e.Line) > maxLineBytes || len(strings.Fields(e.Line)) > maxLineWords:
		return Entry{}, false, offSchema(fmt.Sprintf("its line is over %d words or %d bytes", maxLineWords, maxLineBytes))
	case len(e.Why) > maxWhyBytes || len(strings.Fields(e.Why)) > maxWhyWords:
		return Entry{}, false, offSchema(fmt.Sprintf("its why is over %d words or %d bytes", maxWhyWords, maxWhyBytes))
	}
	for _, f := range a.Files {
		if slices.Contains(t.FilesTouched, f) && !slices.Contains(e.Files, f) {
			e.Files = append(e.Files, f)
		}
	}
	return e, true, nil
}

// oneLine keeps s to one line, its spaces collapsed, whatever the model wrote.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
