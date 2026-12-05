package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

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

// Action returns the input and the output of a call of a tool as they are queued. It expects them
// as the agent gives them to its hooks: the input a JSON object, the output a JSON value (an
// object, an array or a string) or a text. A JSON one is read, each of its strings redacted on its
// own, as its tool wrote it, and as JSON again when it holds JSON (what a command printed), then it
// is encoded again and redacted whole, for the secrets its names say; a text is redacted as it is.
// An input that names a secret file keeps its paths alone, its other values replaced by the Marker
// of a secret file, or is replaced whole when it is not a JSON object; its output is dropped
// (DroppedOutput): what the tool read or wrote of such a file is secret under any name.
func (c Cleaner) Action(input, output string) (string, string) {
	if c.filter.NamesSecretFile(input) {
		input, output = secretFileInput(input), DroppedOutput
	}
	return trim(c.redactJSON(input), c.budgets.input()), trim(c.redactJSON(output), c.budgets.output())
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

// redactJSON redacts text as JSON when it is a JSON object, array or string, and as a text
// otherwise. Each string of the JSON is redacted on its own, decoded: a secret its escapes hide from
// the filter, layer upon layer when a tool prints the JSON a command printed, is then plain. The
// JSON encoded again is redacted whole, for the secrets only their names say ("password": "x").
func (c Cleaner) redactJSON(text string) string {
	if start := strings.TrimLeft(text, " \t\r\n"); start == "" || strings.IndexByte(`{["`, start[0]) < 0 {
		return c.filter.Redact(text)
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var out bytes.Buffer
	if !c.redactValue(dec, &out) {
		return c.filter.Redact(text)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return c.filter.Redact(text)
	}
	return c.filter.Redact(out.String())
}

// redactValue writes the next value of dec to out, its strings redacted and its keys as they are,
// or returns false when dec holds no JSON.
func (c Cleaner) redactValue(dec *json.Decoder, out *bytes.Buffer) bool {
	token, err := dec.Token()
	if err != nil {
		return false
	}
	switch v := token.(type) {
	case json.Delim:
		return c.redactContainer(dec, out, v)
	case string:
		writeJSONString(out, c.redactString(v))
	case json.Number:
		out.WriteString(v.String())
	case bool:
		out.WriteString(strconv.FormatBool(v))
	default:
		out.WriteString("null")
	}
	return true
}

// redactContainer writes the object or the array open opens, through the delimiter that closes it,
// or returns false when dec holds no JSON.
func (c Cleaner) redactContainer(dec *json.Decoder, out *bytes.Buffer, open json.Delim) bool {
	out.WriteString(open.String())
	for i := 0; dec.More(); i++ {
		if i > 0 {
			out.WriteByte(',')
		}
		if open == '{' {
			key, err := dec.Token()
			name, ok := key.(string)
			if err != nil || !ok {
				return false
			}
			writeJSONString(out, name)
			out.WriteByte(':')
		}
		if !c.redactValue(dec, out) {
			return false
		}
	}
	token, err := dec.Token()
	end, ok := token.(json.Delim)
	if err != nil || !ok {
		return false
	}
	out.WriteString(end.String())
	return true
}

// redactString redacts a string of a JSON: as JSON when it holds an object or an array, as a text
// otherwise.
func (c Cleaner) redactString(text string) string {
	if start := strings.TrimLeft(text, " \t\r\n"); start != "" && (start[0] == '{' || start[0] == '[') {
		return c.redactJSON(text)
	}
	return c.filter.Redact(text)
}

// writeJSONString writes text to out as a JSON string, its <, > and & as they are.
func writeJSONString(out *bytes.Buffer, text string) {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	// A string always encodes.
	_ = enc.Encode(text)
	out.Truncate(out.Len() - 1)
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
