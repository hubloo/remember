package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/hubloo/remember/internal/model"
)

// result is the JSON result claude prints in print mode with --output-format=json.
type result struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	// Result is the answer, or what went wrong when IsError is set.
	Result string `json:"result"`
	// StructuredOutput is the value that follows the schema of the request, when it had one.
	StructuredOutput json.RawMessage `json:"structured_output"`
	Usage            usage           `json:"usage"`
}

type usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// interpret reads the response in what claude printed on its output.
func interpret(stdout []byte, schema bool) (model.Response, error) {
	r, ok := parse(stdout)
	if !ok {
		return model.Response{}, fmt.Errorf("%w: claude printed no result", model.ErrFailed)
	}
	if r.IsError || r.Subtype != "success" {
		return model.Response{}, fmt.Errorf("%w: claude failed (%s)", model.ErrFailed, r.Subtype)
	}
	resp := model.Response{
		Text: r.Result,
		Usage: model.Usage{
			InputTokens:      r.Usage.InputTokens,
			OutputTokens:     r.Usage.OutputTokens,
			CacheReadTokens:  r.Usage.CacheReadInputTokens,
			CacheWriteTokens: r.Usage.CacheCreationInputTokens,
		},
	}
	if schema {
		var value bytes.Buffer
		if json.Compact(&value, r.StructuredOutput) != nil || value.String() == "null" {
			return model.Response{}, fmt.Errorf("%w: the answer does not follow the schema", model.ErrFailed)
		}
		resp.Text = value.String()
	}
	return resp, nil
}

// parse finds the result in the output of claude: the whole output, or else its last line that is
// one, should a warning come before it.
func parse(stdout []byte) (result, bool) {
	if r, ok := parseLine(stdout); ok {
		return r, true
	}
	lines := bytes.Split(stdout, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if r, ok := parseLine(lines[i]); ok {
			return r, true
		}
	}
	return result{}, false
}

func parseLine(line []byte) (result, bool) {
	var r result
	if json.Unmarshal(bytes.TrimSpace(line), &r) != nil || r.Type != "result" {
		return result{}, false
	}
	return r, true
}
