package capture_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture"
)

// fakeFilter redacts the word s3cret, as a secret of the family fake, and finds a secret file in
// an input that names .env.
type fakeFilter struct{}

func (fakeFilter) Redact(text string) string {
	return strings.ReplaceAll(text, "s3cret", capture.Marker("fake"))
}

func (fakeFilter) NamesSecretFile(input string) bool {
	return strings.Contains(input, ".env")
}

func TestActionRedactsTheInputAndTheOutput(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})

	input, output := cleaner.Action(`{"command":"login s3cret"}`, "token s3cret saved")

	assert.JSONEq(t, `{"command":"login [redacted fake]"}`, input)
	assert.Equal(t, "token [redacted fake] saved", output)
}

func TestActionRedactsEachStringOfAJSONDecoded(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	for _, c := range []struct{ name, text, want string }{
		{"an object", `{"command":"login s\u0033cret"}`, `{"command":"login [redacted fake]"}`},
		{"an array", `["s\u0033cret", 1.50, true, null]`, `["[redacted fake]",1.50,true,null]`},
		{"a string", `"s\u0033cret"`, `"[redacted fake]"`},
		{"json in a string", `{"stdout":"{\"token\":\"s\\u0033cret\"}"}`, `{"stdout":"{\"token\":\"[redacted fake]\"}"}`},
		{
			"json in json in a string", `{"stdout":"{\"config\":\"{\\\"token\\\":\\\"s\\\\u0033cret\\\"}\"}"}`,
			`{"stdout":"{\"config\":\"{\\\"token\\\":\\\"[redacted fake]\\\"}\"}"}`,
		},
		{"a json string printed", `{"stdout":"\"s\\u0033cret\""}`, `{"stdout":"\"[redacted fake]\""}`},
		{"the order of the keys", `{"b":"s\u0033cret","a":1}`, `{"b":"[redacted fake]","a":1}`},
		{"no html escape", `{"command":"a && b <c>"}`, `{"command":"a && b <c>"}`},
	} {
		input, output := cleaner.Action(c.text, c.text)

		assert.Equal(t, c.want, input, c.name)
		assert.Equal(t, c.want, output, c.name)
	}
}

// spanning is fakeFilter that redacts as well what lies between << and >>, across lines but not
// across the quotes of a JSON, as a private key in PEM from its first line to its last.
type spanning struct{ fakeFilter }

var span = regexp.MustCompile(`<<[^"\n>]*(?:\n[^"\n>]*)*>>`)

func (s spanning) Redact(text string) string {
	return span.ReplaceAllString(s.fakeFilter.Redact(text), capture.Marker("span"))
}

func TestActionRedactsTheStringsOfAJSONAloneAndTogether(t *testing.T) {
	cleaner := capture.NewCleaner(spanning{}, capture.Budgets{})
	for _, c := range []struct{ name, text, want string }{
		{
			"a secret its lines split", `{"source":["a\n","<<b\n","c\n",">>d\n","e s3cret\n"],"n":1}`,
			`{"source":["a\n","[redacted span]","","d\n","e [redacted fake]\n"],"n":1}`,
		},
		{"two secrets", `["<<a","b>>","c","<<d","e>>","f"]`, `["[redacted span]\nc\n[redacted span]","","","","","f"]`},
		{"a secret within a line", `["a <<b>> c","d"]`, `["a [redacted span] c","d"]`},
		{"no secret across its lines", `["a","b s3cret"]`, `["a","b [redacted fake]"]`},
		{"a line of json", `["{\"token\":\"s\\u0033cret\"}","<<b"]`, `["{\"token\":\"[redacted fake]\"}","<<b"]`},
		{
			"a line of json amid secrets", `["<<a","b>>","{\"note\":\"s\\u0033cret\"}","<<c","d>>"]`,
			`["[redacted span]\n{\"note\":\"[redacted fake]\"}\n[redacted span]","","","",""]`,
		},
		{"strings and more", `["<<a",1,"b>>"]`, `["[redacted span]",1,""]`},
		{"objects", `[{"line":"<<a","n":1},{"line":"b>>","n":2},{"line":"c","n":3}]`, `[{"line":"[redacted span]","n":1},{"line":"","n":2},{"line":"c","n":3}]`},
		{"nested", `{"a":{"b":["x <<a"]},"c":"b>> y"}`, `{"a":{"b":["x [redacted span]"]},"c":" y"}`},
		{"names", `{"<<a":"b","c>>":"d"}`, `{"<<a":"b","c>>":"d"}`},
		{"one string", `["<<a"]`, `["<<a"]`},
		{"none", `[]`, `[]`},
	} {
		_, output := cleaner.Action("{}", c.text)

		assert.Equal(t, c.want, output, c.name)
	}
}

func TestActionRedactsAsATextWhatIsNoJSON(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	for _, text := range []string{
		`{"command":"login s3cret"} and more`,
		`{"command":"login s3cret"`,
		`[1, 2] s3cret`,
		`"s3cret`,
		"s3cret",
		"",
	} {
		_, output := cleaner.Action("{}", text)

		assert.Equal(t, strings.ReplaceAll(text, "s3cret", capture.Marker("fake")), output, text)
	}
}

// spanFilter redacts as fakeFilter does, and the word s3cret written over two lines too.
type spanFilter struct{ fakeFilter }

func (spanFilter) Redact(text string) string {
	return strings.ReplaceAll(fakeFilter{}.Redact(text), "s3\ncret", capture.Marker("fake"))
}

func TestActionRedactsEachLineOfJSONOfALog(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	for _, c := range []struct{ name, text, want string }{
		{
			"lines of json among lines of text",
			"starting s3cret\n{\"msg\":\"s\\u0033cret\"}\r\n[\"s\\u0033cret\"]\n[INFO] s3cret\n",
			"starting [redacted fake]\n{\"msg\":\"[redacted fake]\"}\r\n[\"[redacted fake]\"]\n[INFO] [redacted fake]\n",
		},
		{"lines of json alone", "{\"a\":\"s\\u0033cret\"}\n{\"b\":1}", "{\"a\":\"[redacted fake]\"}\n{\"b\":1}"},
		{"a line of json cut", "{\"a\":1}\n{\"b\":\"s\\u0033cret\"", "{\"a\":1}\n{\"b\":\"s\\u0033cret\""},
		{"an indented line", "{\"a\":1}\n  {\"b\":\"s\\u0033cret\"}", "{\"a\":1}\n  {\"b\":\"[redacted fake]\"}"},
		{"a line of json first", "{\"b\":\"s\\u0033cret\"}\nexit status 1", "{\"b\":\"[redacted fake]\"}\nexit status 1"},
		{"a numbered line", "     1\u2192{\"b\":\"s\\u0033cret\"}", "     1\u2192{\"b\":\"[redacted fake]\"}"},
		{"a line of a search", "\napp.log:12:[\"s\\u0033cret\"]", "\napp.log:12:[\"[redacted fake]\"]"},
		{"a line of a service", "web-1  | {\"b\":\"s\\u0033cret\"}\n", "web-1  | {\"b\":\"[redacted fake]\"}\n"},
		{"json after a word", "if x {\"b\":\"s\\u0033cret\"}\n", "if x {\"b\":\"s\\u0033cret\"}\n"},
	} {
		_, output := cleaner.Action("{}", c.text)

		assert.Equal(t, c.want, output, c.name)
	}
}

// nameFilter redacts as fakeFilter does, and the line after a line that ends with password:, as a
// value a name gives on the next line.
type nameFilter struct{ fakeFilter }

var valueBelow = regexp.MustCompile(`password:\n[^\n]*`)

func (nameFilter) Redact(text string) string {
	return valueBelow.ReplaceAllString(fakeFilter{}.Redact(text), "password:\n"+capture.Marker("fake"))
}

func TestActionRedactsASecretOverLinesOfTextAndOfJSON(t *testing.T) {
	for _, c := range []struct {
		name   string
		filter capture.SecretFilter
		text   string
		want   string
	}{
		{"over lines of text between lines of json", spanFilter{}, "{\"a\":1}\ns3\ncret\n{\"b\":2}\n", "{\"a\":1}\n[redacted fake]\n{\"b\":2}\n"},
		{"a name on a line of text and its value on a line of json", nameFilter{}, "{\"a\":1}\nthe password:\n{\"value\":\"x9\"}\n", "{\"a\":1}\nthe password:\n[redacted fake]\n"},
	} {
		cleaner := capture.NewCleaner(c.filter, capture.Budgets{})

		_, output := cleaner.Action("{}", c.text)

		assert.Equal(t, c.want, output, c.name)
	}
}

func TestActionTrimsTheInputAndTheOutputToTheirBudgets(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{Input: 100, Output: 200})
	long := strings.Repeat("x", 1000)

	input, output := cleaner.Action(long, long)

	assert.LessOrEqual(t, len(input), 100)
	assert.Greater(t, len(input), 64)
	assert.LessOrEqual(t, len(output), 200)
	assert.Greater(t, len(output), 164)
}

func TestActionKeepsOnlyThePathsOfAnInputOnASecretFile(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	for _, c := range []struct{ tool, input, want string }{
		{"Read", `{"file_path":"/app/.env","offset":10}`, `{"file_path":"/app/.env","offset":"[redacted secret file]"}`},
		{
			"Write", `{"file_path":"/app/.env","content":"API_KEY=f4k3"}`,
			`{"file_path":"/app/.env","content":"[redacted secret file]"}`,
		},
		{
			"Edit", `{"file_path":"/app/.env.local","old_string":"A=1","new_string":"A=2","replace_all":false}`,
			`{"file_path":"/app/.env.local","old_string":"[redacted secret file]","new_string":"[redacted secret file]",` +
				`"replace_all":"[redacted secret file]"}`,
		},
		{
			"MultiEdit", `{"file_path":"/app/.env","edits":[{"old_string":"A=1","new_string":"A=2"}]}`,
			`{"file_path":"/app/.env","edits":"[redacted secret file]"}`,
		},
		{
			"NotebookEdit", `{"notebook_path":"/app/.env.ipynb","cell_id":"a1","new_source":"API_KEY=f4k3"}`,
			`{"notebook_path":"/app/.env.ipynb","cell_id":"[redacted secret file]","new_source":"[redacted secret file]"}`,
		},
		{
			"Grep", `{"pattern":"API_KEY=\\w+","glob":".env*","path":"/app","output_mode":"content"}`,
			`{"pattern":"[redacted secret file]","glob":"[redacted secret file]","path":"/app","output_mode":"[redacted secret file]"}`,
		},
		{"Bash", `{"command":"cat .env","description":"Show the settings"}`, `{"command":"[redacted secret file]","description":"[redacted secret file]"}`},
	} {
		input, output := cleaner.Action(c.input, "API_KEY=f4k3")

		assert.JSONEq(t, c.want, input, c.tool)
		assert.Equal(t, capture.DroppedOutput, output, c.tool)
	}
}

func TestActionReplacesWholeAnInputOnASecretFileThatIsNoObject(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	for _, input := range []string{"cat .env", `["cat", ".env"]`, `"cat .env"`, `{"command":"cat .env"`} {
		cleaned, output := cleaner.Action(input, "API_KEY=f4k3")

		assert.Equal(t, capture.Marker("secret file"), cleaned, input)
		assert.Equal(t, capture.DroppedOutput, output, input)
	}
}

func TestMessageAndAnswerAreRedactedAndTrimmed(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{Message: 100, Answer: 200})
	long := strings.Repeat("x", 1000)

	assert.Equal(t, "my [redacted fake]", cleaner.Message("my s3cret"))
	assert.Equal(t, "the [redacted fake]", cleaner.Answer("the s3cret"))
	assert.LessOrEqual(t, len(cleaner.Message(long)), 100)
	assert.LessOrEqual(t, len(cleaner.Answer(long)), 200)
	assert.Greater(t, len(cleaner.Answer(long)), 100)
}

func TestMessageAndAnswerTakeTheirDefaultBudgets(t *testing.T) {
	cleaner := capture.NewCleaner(fakeFilter{}, capture.Budgets{})
	long := strings.Repeat("x", 4*capture.DefaultMessageBudget)

	assert.LessOrEqual(t, len(cleaner.Message(long)), capture.DefaultMessageBudget)
	assert.Greater(t, len(cleaner.Message(long)), capture.DefaultMessageBudget-64)
	assert.LessOrEqual(t, len(cleaner.Answer(long)), capture.DefaultAnswerBudget)
	assert.Greater(t, len(cleaner.Answer(long)), capture.DefaultAnswerBudget-64)
}
