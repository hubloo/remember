package capture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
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

// redactJSON redacts text as JSON when it is a JSON object, array or string, and line by line
// otherwise, each line that is a JSON object or an array as JSON (a log of JSON, the output of
// jq -c), the others as a text. Each string of the JSON is redacted on its own, decoded: a
// secret its escapes hide from the filter, layer upon layer when a tool prints the JSON a command
// printed, is then plain. Its strings are read together as well, in their order, for a secret
// they split (redactStrings). The JSON encoded again is redacted whole, for the secrets only their
// names say ("password": "x").
func (c Cleaner) redactJSON(text string) string {
	redacted, _ := c.redactAsJSON(text)
	return redacted
}

// redactAsJSON redacts text as redactJSON does, and says whether it read some of it as JSON.
func (c Cleaner) redactAsJSON(text string) (string, bool) {
	if holdsJSON(text) {
		if redacted, ok := c.redactJSONValue(text); ok {
			return redacted, true
		}
	}
	return c.redactJSONLines(text)
}

// redactJSONValue redacts text as JSON, or returns false when it is not one JSON value.
func (c Cleaner) redactJSONValue(text string) (string, bool) {
	pieces, ok := readJSON(text)
	if !ok {
		return "", false
	}
	var values []string
	for _, p := range pieces {
		if value, isString := p.token.(string); isString && !p.name {
			values = append(values, value)
		}
	}
	values = c.redactStrings(values)
	var out bytes.Buffer
	for _, p := range pieces {
		out.WriteString(p.before)
		switch v := p.token.(type) {
		case json.Delim:
			out.WriteString(v.String())
		case string:
			if !p.name {
				v, values = values[0], values[1:]
			}
			writeJSONString(&out, v)
		case json.Number:
			out.WriteString(v.String())
		case bool:
			out.WriteString(strconv.FormatBool(v))
		default:
			out.WriteString("null")
		}
	}
	return c.filter.Redact(out.String()), true
}

// redactJSONLines redacts each line of text that is a JSON object or array as JSON, behind the
// prefix a line may have, which stays as it is, then the whole text, those lines redacted, as a
// text: a secret over several lines (a private key, a name on a line and its value on the next)
// stays whole, whichever lines are JSON. It says whether a line was JSON.
func (c Cleaner) redactJSONLines(text string) (string, bool) {
	var b strings.Builder
	last := 0
	for start := 0; start < len(text); {
		end := strings.IndexByte(text[start:], '\n') + 1
		if end == 0 {
			end = len(text)
		} else {
			end += start
		}
		line := strings.TrimRight(text[start:end], "\r\n")
		if from := jsonStart(line); from >= 0 {
			if redacted, ok := c.redactJSONValue(line[from:]); ok {
				b.WriteString(text[last : start+from])
				b.WriteString(redacted)
				last = start + len(line)
			}
		}
		start = end
	}
	if last == 0 {
		return c.filter.Redact(text), false
	}
	b.WriteString(text[last:])
	return c.filter.Redact(b.String()), true
}

// jsonLinePrefix is what may come before a line of JSON: blanks, the number of the line as cat -n,
// a read or a search prints it (2\t, 2→, 2:, app.log:2:), or the name of the service of a log of
// compose (web-1  | ).
var jsonLinePrefix = regexp.MustCompile(`^[ \t]*(?:(?:[^\s:]+[:-])?[0-9]+[\t:→-]|[A-Za-z0-9_.-]+[ \t]*\|)?[ \t]*$`)

// jsonStart returns where the JSON object or array a line may hold starts, at its first brace or
// bracket behind its prefix, or -1 when it holds none there.
func jsonStart(line string) int {
	from := strings.IndexAny(line, "{[")
	if from < 0 || from > 0 && !jsonLinePrefix.MatchString(line[:from]) {
		return -1
	}
	return from
}

// piece is a token of a JSON as redactJSON reads it: what comes before it, a comma or a colon, and
// whether it is the name of a member.
type piece struct {
	token  json.Token
	before string
	name   bool
}

// readJSON returns the tokens of text, or false when text holds anything but one JSON value.
func readJSON(text string) ([]piece, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	// open are the objects and arrays open, with how many tokens each holds so far, names and
	// values alike.
	type container struct {
		object bool
		tokens int
	}
	var open []container
	var pieces []piece
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return pieces, len(pieces) > 0 && len(open) == 0
		}
		if err != nil || len(open) == 0 && len(pieces) > 0 {
			return nil, false
		}
		p := piece{token: token}
		if d, ok := token.(json.Delim); ok && (d == '}' || d == ']') {
			open = open[:len(open)-1]
			pieces = append(pieces, p)
			continue
		}
		if len(open) > 0 {
			top := &open[len(open)-1]
			switch {
			case top.object && top.tokens%2 == 1:
				p.before = ":"
			case top.tokens > 0:
				p.before = ","
			}
			p.name = top.object && top.tokens%2 == 0
			top.tokens++
		}
		pieces = append(pieces, p)
		if d, ok := token.(json.Delim); ok {
			open = append(open, container{object: d == '{'})
		}
	}
}

// redactStrings returns the strings of a JSON, in their order, each redacted on its own, then read
// together as the lines of one text: a secret its strings split, such as a private key the source
// of a notebook keeps line by line, or a log a line per object, is one only to the filter that
// reads them together. Where the filter reads them otherwise together than apart, the first string
// it read otherwise takes what it read together, through the last, the strings between are left
// empty, and the last keeps what follows.
func (c Cleaner) redactStrings(texts []string) []string {
	// The filter reads together each string as it is, but a string read as JSON, whole or some of
	// its lines, which goes redacted already: the filter only takes more from what a string lost on
	// its own.
	redacted := make([]string, len(texts))
	together := make([]string, len(texts))
	alone := make([]string, len(texts))
	filled := 0
	for i, text := range texts {
		var asJSON bool
		redacted[i], asJSON = c.redactAsJSON(text)
		together[i], alone[i] = text, redacted[i]
		if asJSON {
			together[i], alone[i] = redacted[i], c.filter.Redact(redacted[i])
		}
		if text != "" {
			filled++
		}
	}
	if filled < 2 {
		return redacted
	}
	whole := c.filter.Redact(strings.Join(together, "\n"))
	apart := strings.Join(alone, "\n")
	if whole == apart {
		return redacted
	}
	// What the filter read otherwise together lies between first and last of the strings apart,
	// first and lastWhole of whole, and the strings from a to b hold it, the line break after a
	// string counted as its own.
	first := commonPrefix(apart, whole)
	n := commonSuffix(apart[first:], whole[first:])
	last, lastWhole := len(apart)-n, len(whole)-n
	a, b := -1, -1
	starts := make([]int, len(alone))
	for i, start := 0, 0; i < len(alone); i++ {
		starts[i] = start
		end := start + len(alone[i])
		if start <= last && end >= first {
			if a < 0 {
				a = i
			}
			b = i
		}
		start = end + 1
	}
	tail := alone[b][last-starts[b]:]
	for i := a; i <= b; i++ {
		redacted[i] = ""
	}
	// What the filter read together is redacted once more on its own, for a secret of a string it
	// read otherwise beside the others.
	redacted[a] = c.filter.Redact(alone[a][:first-starts[a]] + whole[first:lastWhole])
	if a == b {
		redacted[a] += tail
	} else {
		redacted[b] = tail
	}
	return redacted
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

// holdsJSON says whether text starts an object, an array or a string, which redactAsJSON reads as
// one JSON value first.
func holdsJSON(text string) bool {
	start := strings.TrimLeft(text, " \t\r\n")
	return start != "" && strings.IndexByte(`{["`, start[0]) >= 0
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
