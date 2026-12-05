package hook

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hubloo/remember/internal/capture"
)

// The bounds of the texts of a turn before the cleaner of capture redacts them: the redaction of
// the megabytes a tool may print would spend the budget of a hook, and the cleaner keeps of a text
// its head and its tail, half its budget each.
const (
	// boundRoom is what a text keeps past twice its budget on each side of its cut, for the
	// secrets the redaction shortens, a private key of 4096 bits taking 3 KiB: what the cleaner
	// keeps of each end lies within what bound kept.
	boundRoom = 4 << 10
	// boundReach is how far a cut goes on to end at a line, or at a blank.
	boundReach = 4 << 10
	// secretReach is how far around a cut the filter looks for a secret the cut would split: the
	// longest secret it recognizes, with what tells it, but for a private key, which may run far
	// longer and which its first and last lines tell (clearHead, clearTail).
	secretReach = 8 << 10
	// keyReach is what bound keeps of each end of a name of a JSON object, a few words in any JSON
	// a tool prints.
	keyReach = 1 << 10
)

// cleaned is the filter of the texts the cleaner of capture cleaned already, which it cuts further.
type cleaned struct{}

func (cleaned) Redact(text string) string { return text }

func (cleaned) NamesSecretFile(string) bool { return false }

// boundKeep is what bound keeps of each end of a text of budget.
func boundKeep(budget int) int { return 2*budget + boundRoom }

// bound returns text as valid UTF-8, the protobuf of the API takes nothing else, cut down to its
// head and its tail, as cutText does, when it is far longer than budget.
func bound(filter capture.SecretFilter, text string, budget int) string {
	keep := boundKeep(budget)
	return cutText(filter, strings.ToValidUTF8(text, "�"), keep, keep)
}

// boundJSON returns text, the input or the output of a tool, as bound does, but for a JSON value,
// cut down as JSON still: the cleaner then reads its strings decoded, which hides no secret behind
// their escapes, and each string is cut as a text.
func boundJSON(filter capture.SecretFilter, text string, budget int) string {
	keep := boundKeep(budget)
	return cutValue(filter, strings.ToValidUTF8(text, "�"), keep, keep, `{["`)
}

// cutValue cuts text down to about head bytes of its start and tail of its end: as JSON when it is
// a JSON value that starts with one of opens, as a text otherwise.
func cutValue(filter capture.SecretFilter, text string, head, tail int, opens string) string {
	if len(text) <= head+tail+2*boundReach {
		return text
	}
	if start := strings.TrimLeft(text, " \t\r\n"); start != "" && strings.IndexByte(opens, start[0]) >= 0 {
		b := bounds{filter: filter, head: int64(head), tail: int64(len(text) - tail)}
		if n, ok := b.read(text); ok {
			var out strings.Builder
			writeNode(&out, b.shrink(n), false)
			return out.String()
		}
	}
	return cutText(filter, text, head, tail)
}

// cutText returns text as it is when it holds little more than head and tail bytes. Otherwise it
// keeps about head bytes of its start and tail of its end around a line that says how many bytes
// it cut, none on a side of zero. A cut splits no word, nor any secret the filter recognizes: it
// goes on to the end of a line within boundReach, else to a blank; in a longer run without a blank
// it drops the run; and it leaves out a secret the filter sees across it whole, and a block of PEM
// it would split.
func cutText(filter capture.SecretFilter, text string, head, tail int) string {
	if len(text) <= head+tail+2*boundReach {
		return text
	}
	end, start := 0, len(text)
	if head > 0 {
		end = headEnd(filter, text, head)
	}
	if tail > 0 {
		start = tailStart(filter, text, len(text)-tail)
	}
	return text[:end] + cutMarker(start-end) + text[start:]
}

// cutMarker is the line that takes the place of n bytes cut, as the cleaner of capture writes it.
func cutMarker(n int) string {
	return "\n[... " + strconv.Itoa(n) + " bytes cut ...]\n"
}

// headEnd returns where the head of text that keeps its first n bytes ends, n+boundReach being
// within text.
func headEnd(filter capture.SecretFilter, text string, n int) int {
	reach := text[n : n+boundReach]
	end := 0
	if i := strings.IndexByte(reach, '\n'); i >= 0 {
		end = n + i
	} else if i := strings.IndexFunc(reach, unicode.IsSpace); i >= 0 {
		end = n + i
	} else {
		end = blankBefore(text, n)
	}
	return clearHead(filter, text, end)
}

// tailStart returns where the tail of text that keeps its bytes from n starts, n-boundReach being
// within text.
func tailStart(filter capture.SecretFilter, text string, n int) int {
	reach := text[n-boundReach : n]
	start := 0
	if i := strings.LastIndexByte(reach, '\n'); i >= 0 {
		start = n - boundReach + i + 1
	} else if i := strings.LastIndexFunc(reach, unicode.IsSpace); i >= 0 {
		start = blankAfter(text, n-boundReach+i)
	} else {
		start = blankAfter(text, n)
	}
	return clearTail(filter, text, start)
}

// clearHead returns end, the end of a head of text, or where the head ends instead so that no
// secret crosses it: before the first secret the filter sees across end, back to a blank, and
// before the first line of a block the head would leave open (capture.ClosedHead), however far
// beyond what the filter sees around end the block goes.
func clearHead(filter capture.SecretFilter, text string, end int) int {
	from, to := max(end-secretReach, 0), min(end+secretReach, len(text))
	if !seesNoneAcross(filter, text, from, end, to) {
		whole := text[from:to]
		if first := from + commonPrefix(whole, filter.Redact(whole)); first < end {
			end = blankBefore(text, first)
		}
	}
	return capture.ClosedHead(text, end)
}

// clearTail returns start, the start of a tail of text, or where the tail starts instead so that
// no secret crosses it: after the last secret the filter sees across start, on to a blank, and
// after the last line of a block the tail would close without opening (capture.OpenedTail).
func clearTail(filter capture.SecretFilter, text string, start int) int {
	from, to := max(start-secretReach, 0), min(start+secretReach, len(text))
	if !seesNoneAcross(filter, text, from, start, to) {
		whole := text[from:to]
		if last := to - commonSuffix(whole, filter.Redact(whole)); last > start {
			start = blankAfter(text, last)
		}
	}
	return capture.OpenedTail(text, start)
}

// seesNoneAcross says whether the filter redacts text[from:to] as its two parts on each side of at:
// no secret it recognizes crosses at.
func seesNoneAcross(filter capture.SecretFilter, text string, from, at, to int) bool {
	whole := text[from:to]
	redacted := filter.Redact(whole)
	return redacted == whole || redacted == filter.Redact(text[from:at])+filter.Redact(text[at:to])
}

// blankBefore returns where the last blank of text before i starts, or 0 when none does.
func blankBefore(text string, i int) int {
	return max(strings.LastIndexFunc(text[:i], unicode.IsSpace), 0)
}

// blankAfter returns where text goes on after its first blank from i, or its end when none is.
func blankAfter(text string, i int) int {
	j := strings.IndexFunc(text[i:], unicode.IsSpace)
	if j < 0 {
		return len(text)
	}
	_, size := utf8.DecodeRuneInString(text[i+j:])
	return i + j + size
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

// node is a value of a JSON as bounds reads it: a string, another value as its JSON, or an array
// or an object of the values it keeps, and where it lies in the text it was read from.
type node struct {
	// kind is '"' for a string, '[' or '{' for an array or an object, 0 for another value.
	kind byte
	// key is the name of the value in the object that holds it.
	key string
	// text is the string, or the JSON of another value.
	text       string
	items      []node
	start, end int64
}

// bounds cut a JSON down to its head, the values that start before head, and its tail, those that
// end after tail; a run of values of the middle is read and dropped at once, the values of a huge
// array of small ones never all held, and leaves a marker in their array or their object.
type bounds struct {
	filter     capture.SecretFilter
	head, tail int64
}

// read returns the JSON value text holds, its values of the middle left out, or false when text
// holds none.
func (b bounds) read(text string) (node, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	n, ok := b.value(dec, dec.InputOffset())
	if !ok {
		return node{}, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return node{}, false
	}
	return n, true
}

// value reads the next value of dec, which starts at start.
func (b bounds) value(dec *json.Decoder, start int64) (node, bool) {
	token, err := dec.Token()
	if err != nil {
		return node{}, false
	}
	n := node{start: start}
	switch v := token.(type) {
	case json.Delim:
		// The token that starts a value opens an array or an object.
		n.kind = '{'
		if v == '[' {
			n.kind = '['
		}
		if !b.items(dec, &n) {
			return node{}, false
		}
	case string:
		n.kind, n.text = '"', v
	case json.Number:
		n.text = v.String()
	case bool:
		n.text = strconv.FormatBool(v)
	default:
		n.text = "null"
	}
	n.end = dec.InputOffset()
	return n, true
}

// items reads the values of n, an array or an object, through the delimiter that closes it.
func (b bounds) items(dec *json.Decoder, n *node) bool {
	var cut int64
	for dec.More() {
		start := dec.InputOffset()
		var key string
		if n.kind == '{' {
			token, err := dec.Token()
			name, ok := token.(string)
			if err != nil || !ok {
				return false
			}
			key = name
		}
		item, ok := b.value(dec, start)
		if !ok {
			return false
		}
		if item.start >= b.head && item.end <= b.tail {
			cut += item.end - item.start
			continue
		}
		if cut > 0 {
			n.items, cut = append(n.items, cutNode(n.kind, cut)), 0
		}
		item.key = key
		n.items = append(n.items, item)
	}
	if cut > 0 {
		n.items = append(n.items, cutNode(n.kind, cut))
	}
	_, err := dec.Token()
	return err == nil
}

// cutNode is the value that takes the place of n bytes of values cut from an array, or of an
// object: a member named by the marker.
func cutNode(container byte, n int64) node {
	marker := "[... " + strconv.FormatInt(n, 10) + " bytes cut ...]"
	if container == '{' {
		return node{key: marker, text: "null"}
	}
	return node{kind: '"', text: marker}
}

// shrink cuts the strings of n across the head or the tail, as JSON when they hold JSON, and the
// names too long for an object.
func (b bounds) shrink(n node) node {
	n.key = cutText(b.filter, n.key, keyReach, keyReach)
	switch n.kind {
	case '"':
		head, tail := 0, 0
		if n.start < b.head && n.end > b.head {
			head = int(b.head - n.start)
		}
		if n.end > b.tail && n.start < b.tail {
			tail = int(n.end - b.tail)
		}
		if head > 0 || tail > 0 {
			n.text = cutValue(b.filter, n.text, head, tail, "{[")
		}
	case '[', '{':
		for i := range n.items {
			n.items[i] = b.shrink(n.items[i])
		}
	}
	return n
}

// writeNode writes n as JSON, after its name when it is a member of an object.
func writeNode(out *strings.Builder, n node, member bool) {
	if member {
		writeString(out, n.key)
		out.WriteByte(':')
	}
	switch n.kind {
	case '"':
		writeString(out, n.text)
	case '[', '{':
		out.WriteByte(n.kind)
		for i, item := range n.items {
			if i > 0 {
				out.WriteByte(',')
			}
			writeNode(out, item, n.kind == '{')
		}
		// The closing delimiter of each is two bytes after its opening one.
		out.WriteByte(n.kind + 2)
	default:
		out.WriteString(n.text)
	}
}

func writeString(out *strings.Builder, text string) {
	// A string always encodes.
	encoded, _ := json.Marshal(text)
	out.Write(encoded)
}
