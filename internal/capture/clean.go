package capture

import "encoding/json"

// Cleaner is the way every text of a turn takes before it is queued: the values of a secret file
// replaced, then the secrets redacted, then the text trimmed to its budget. Redacting before
// trimming keeps a cut from splitting a secret into a part no pattern recognizes, and measures
// the budget on what is kept.
type Cleaner struct {
	filter  SecretFilter
	budgets Budgets
}

// NewCleaner returns the Cleaner that redacts with filter and trims to budgets.
func NewCleaner(filter SecretFilter, budgets Budgets) Cleaner {
	return Cleaner{filter: filter, budgets: budgets}
}

// Action returns the input and the output of a call of a tool as they are queued. An input that
// names a secret file keeps its paths alone, its other values replaced by the Marker of a secret
// file, or is replaced whole when it is not a JSON object; its output is dropped (DroppedOutput):
// what the tool read or wrote of such a file is secret under any name.
func (c Cleaner) Action(input, output string) (string, string) {
	if c.filter.NamesSecretFile(input) {
		input, output = secretFileInput(input), DroppedOutput
	}
	return c.clean(input, c.budgets.input()), c.clean(output, c.budgets.output())
}

// Message returns the message of the user as it is queued.
func (c Cleaner) Message(text string) string {
	return c.clean(text, c.budgets.message())
}

// Answer returns an answer of the agent as it is queued.
func (c Cleaner) Answer(text string) string {
	return c.clean(text, c.budgets.answer())
}

func (c Cleaner) clean(text string, budget int) string {
	return trim(c.filter.Redact(text), budget)
}

// secretFile is the family of the values of a secret file.
const secretFile = "secret file"

var (
	// pathFields are the fields of the input of a tool that name the file it works on: file_path
	// (Read, Write, Edit, MultiEdit), path (Grep, Glob) and notebook_path (NotebookEdit). They say
	// which file a turn touched, never what it holds.
	pathFields = map[string]bool{"file_path": true, "path": true, "notebook_path": true}
	// secretFileValue replaces each other value of the input of a tool on a secret file.
	secretFileValue = json.RawMessage(`"` + Marker(secretFile) + `"`)
)

// secretFileInput keeps the path fields of input, the input of a tool on a secret file, and
// replaces each of its other values: the content Write puts in it, the strings Edit and MultiEdit
// change, the source NotebookEdit writes, the pattern and the glob of Grep, the command of Bash.
// An input that is not a JSON object is replaced whole.
func secretFileInput(input string) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(input), &fields); err != nil || fields == nil {
		return Marker(secretFile)
	}
	for name := range fields {
		if !pathFields[name] {
			fields[name] = secretFileValue
		}
	}
	kept, err := json.Marshal(fields)
	if err != nil {
		return Marker(secretFile)
	}
	return string(kept)
}
