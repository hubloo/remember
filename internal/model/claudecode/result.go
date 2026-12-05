package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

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
	// StopReason is why the model stopped: refusal when it refused to answer.
	StopReason string `json:"stop_reason"`
	// TerminalReason is why the call ended: prompt_too_long for a prompt over what the model
	// reads at once.
	TerminalReason string `json:"terminal_reason"`
	// APIError names what went wrong, such as no_credential or max_output_tokens.
	APIError string `json:"api_error"`
	// APIErrorStatus is the HTTP status of the error of the API, zero without one.
	APIErrorStatus int   `json:"api_error_status"`
	Usage          usage `json:"usage"`
}

type usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// The failures that leave the provider out of reach until someone acts on the server, or the
// network comes back: a login missing or refused, no credit left, a model the provider does not
// know, an API claude cannot reach (a connection refused, a name that does not resolve, a proxy
// that refuses, a certificate it does not trust). Every other failure may pass.
var (
	unavailableStatuses = []int{
		http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound,
	}
	unavailableErrors = []string{
		"no_credential", "token_revoked", "provider_credentials", "api_key_auth_disabled",
		"authentication_failed", "oauth_org_not_allowed", "billing_error", "model_not_found",
		"connection_failed", "tls_untrusted_ca", "tls_cert_signature_failure", "tls_cert_invalid",
		"client_certificate",
	}
)

// unknownOption is how claude refuses an option it does not know, which an older claude does.
var unknownOption = regexp.MustCompile(`unknown option '(--[a-z-]+)`)

// interpret reads the response in what claude printed on its output, or why there is none. The
// error names the codes claude gave, never the text of its result, which may hold the answer.
func interpret(stdout, stderr []byte, schema bool) (model.Response, error) {
	r, ok := parse(stdout)
	if !ok {
		if option := unknownOption.FindSubmatch(stderr); option != nil {
			return model.Response{}, fmt.Errorf("%w: claude does not know the option %s: update it",
				model.ErrUnavailable, option[1])
		}
		return model.Response{}, fmt.Errorf("%w: claude printed no result", model.ErrFailed)
	}
	if err := r.err(); err != nil {
		return model.Response{}, err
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

// err is the error the result stands for, nil for an answer.
func (r result) err() error {
	switch {
	case r.StopReason == "refusal":
		return fmt.Errorf("%w: the model refused to answer", model.ErrRefused)
	case r.APIError == "max_output_tokens" || r.StopReason == "max_tokens":
		return fmt.Errorf("%w: the answer reached the maximum output tokens", model.ErrTruncated)
	case r.TerminalReason == "prompt_too_long":
		return fmt.Errorf("%w: the prompt is over what the model reads at once", model.ErrPromptTooLong)
	case !r.IsError && r.Subtype == "success":
		return nil
	case slices.Contains(unavailableStatuses, r.APIErrorStatus) || slices.Contains(unavailableErrors, r.APIError):
		return fmt.Errorf("%w: claude failed (%s)", model.ErrUnavailable, r.codes())
	default:
		return fmt.Errorf("%w: claude failed (%s)", model.ErrFailed, r.codes())
	}
}

// codes names what went wrong from the codes of the result.
func (r result) codes() string {
	var codes []string
	if r.Subtype != "success" {
		codes = append(codes, r.Subtype)
	}
	if r.APIErrorStatus != 0 {
		codes = append(codes, "status "+strconv.Itoa(r.APIErrorStatus))
	}
	if r.APIError != "" {
		codes = append(codes, r.APIError)
	}
	if len(codes) == 0 {
		return "no code given"
	}
	return strings.Join(codes, ", ")
}

// capped keeps the first bytes written to it, up to its size, and drops the others.
type capped struct {
	bytes []byte
	size  int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.size - len(c.bytes); room > 0 {
		c.bytes = append(c.bytes, p[:min(room, len(p))]...)
	}
	return len(p), nil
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
