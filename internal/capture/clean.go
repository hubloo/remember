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
	return c.redactToken(dec, out, token)
}

// redactToken writes the value token starts, read from dec, as redactValue does.
func (c Cleaner) redactToken(dec *json.Decoder, out *bytes.Buffer, token json.Token) bool {
	switch v := token.(type) {
	case json.Delim:
		if v == '[' {
			return c.redactArray(dec, out)
		}
		return c.redactObject(dec, out)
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

// redactObject writes the object whose brace dec read, through the brace that closes it, or
// returns false when dec holds no JSON.
func (c Cleaner) redactObject(dec *json.Decoder, out *bytes.Buffer) bool {
	out.WriteByte('{')
	for i := 0; dec.More(); i++ {
		if i > 0 {
			out.WriteByte(',')
		}
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return false
		}
		writeJSONString(out, name)
		out.WriteByte(':')
		if !c.redactValue(dec, out) {
			return false
		}
	}
	return closeContainer(dec, out)
}

// redactArray writes the array whose bracket dec read, through the bracket that closes it, or
// returns false when dec holds no JSON. An array of strings alone is redacted as lines too
// (redactLines).
func (c Cleaner) redactArray(dec *json.Decoder, out *bytes.Buffer) bool {
	// The strings of the array, and the other values redacted, nil in the place of a string.
	var texts []string
	var values [][]byte
	lines := true
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return false
		}
		if text, ok := token.(string); ok {
			texts, values = append(texts, text), append(values, nil)
			continue
		}
		var value bytes.Buffer
		if !c.redactToken(dec, &value, token) {
			return false
		}
		texts, values, lines = append(texts, ""), append(values, value.Bytes()), false
	}
	if lines {
		texts = c.redactLines(texts)
	}
	out.WriteByte('[')
	for i, text := range texts {
		if i > 0 {
			out.WriteByte(',')
		}
		switch {
		case lines:
			writeJSONString(out, text)
		case values[i] != nil:
			out.Write(values[i])
		default:
			writeJSONString(out, c.redactString(text))
		}
	}
	return closeContainer(dec, out)
}

// closeContainer writes the delimiter that closes the object or the array dec read the values of,
// or returns false when dec holds no JSON.
func closeContainer(dec *json.Decoder, out *bytes.Buffer) bool {
	token, err := dec.Token()
	end, ok := token.(json.Delim)
	if err != nil || !ok {
		return false
	}
	out.WriteString(end.String())
	return true
}

// redactLines returns the strings of an array that holds nothing else redacted, each on its own,
// then as the lines of one text: a secret its strings split, such as a private key the source of a
// notebook keeps line by line, is one only to the filter that reads them together. The strings the
// filter reads otherwise together than apart become one string, redacted as they are together.
func (c Cleaner) redactLines(lines []string) []string {
	// The filter reads together each string as it is, but a string that holds JSON, which goes
	// redacted as JSON already: the filter only takes more from what a string lost on its own.
	redacted := make([]string, len(lines))
	together := make([]string, len(lines))
	alone := make([]string, len(lines))
	for i, line := range lines {
		redacted[i] = c.redactString(line)
		together[i], alone[i] = line, redacted[i]
		if holdsJSON(line) {
			together[i], alone[i] = redacted[i], c.filter.Redact(redacted[i])
		}
	}
	whole := c.filter.Redact(strings.Join(together, "\n"))
	apart := strings.Join(alone, "\n")
	if whole == apart {
		return redacted
	}
	// What the filter read otherwise together lies between first and last of the strings apart,
	// and the strings from a to b hold it, the line break after a string counted as its own.
	first := commonPrefix(apart, whole)
	last := len(apart) - commonSuffix(apart[first:], whole[first:])
	a, b, from, to := -1, -1, 0, 0
	for i, start := 0, 0; i < len(alone); i++ {
		end := start + len(alone[i])
		if start <= last && end >= first {
			if a < 0 {
				a, from = i, start
			}
			b, to = i, end
		}
		start = end + 1
	}
	merged := whole[from : len(whole)-(len(apart)-to)]
	return append(append(redacted[:a:a], merged), redacted[b+1:]...)
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func commonSuffix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

// redactString redacts a string of a JSON: as JSON when it holds an object or an array, as a text
// otherwise.
func (c Cleaner) redactString(text string) string {
	if holdsJSON(text) {
		return c.redactJSON(text)
	}
	return c.filter.Redact(text)
}

// holdsJSON says whether a string of a JSON holds an object or an array, which redactString
// redacts as JSON.
func holdsJSON(text string) bool {
	start := strings.TrimLeft(text, " \t\r\n")
	return start != "" && (start[0] == '{' || start[0] == '[')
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
