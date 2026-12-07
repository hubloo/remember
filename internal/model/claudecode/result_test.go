package claudecode_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

func TestCompleteMapsTheFailuresOfClaude(t *testing.T) {
	// The results are those claude prints for each failure, its text standing for what the
	// answer may hold.
	tests := []struct {
		name   string
		result map[string]any
		want   error
		says   string
	}{
		{
			name:   "a refusal",
			result: map[string]any{"is_error": true, "stop_reason": "refusal", "result": "the text"},
			want:   model.ErrRefused,
			says:   "the model refused to answer",
		},
		{
			name:   "an answer past its bound",
			result: map[string]any{"is_error": true, "api_error": "max_output_tokens", "result": "the text"},
			want:   model.ErrTruncated,
			says:   "the maximum output tokens",
		},
		{
			name:   "an answer stopped at its bound",
			result: map[string]any{"is_error": false, "stop_reason": "max_tokens", "result": "the text"},
			want:   model.ErrTruncated,
			says:   "the maximum output tokens",
		},
		{
			name: "a prompt too long",
			result: map[string]any{
				"is_error": true, "api_error_status": 400, "api_error_type": "invalid_request_error",
				"terminal_reason": "prompt_too_long", "result": "the text",
			},
			want: model.ErrPromptTooLong,
			says: "the prompt is over what the model reads at once",
		},
		{
			name:   "no login",
			result: map[string]any{"is_error": true, "api_error": "no_credential", "result": "the text"},
			want:   model.ErrCredentialsRefused,
			says:   "claude failed with the server's credentials (no_credential)",
		},
		{
			name:   "a key refused",
			result: map[string]any{"is_error": true, "api_error_status": 401, "result": "the text"},
			want:   model.ErrCredentialsRefused,
			says:   "claude failed with the server's credentials (status 401)",
		},
		{
			name:   "no credit",
			result: map[string]any{"is_error": true, "api_error_status": 402, "result": "the text"},
			want:   model.ErrCredentialsRefused,
			says:   "status 402",
		},
		{
			name:   "a model the account may not use",
			result: map[string]any{"is_error": true, "api_error_status": 403, "result": "the text"},
			want:   model.ErrCredentialsRefused,
			says:   "status 403",
		},
		{
			name:   "a model the provider does not know",
			result: map[string]any{"is_error": true, "api_error_status": 404, "result": "the text"},
			want:   model.ErrCredentialsUnavailable,
			says:   "status 404",
		},
		{
			name:   "an API that cannot be reached",
			result: map[string]any{"is_error": true, "api_error": "connection_failed", "result": "the text"},
			want:   model.ErrCredentialsUnavailable,
			says:   "claude failed with the server's credentials (connection_failed)",
		},
		{
			name:   "an API whose certificate claude does not trust",
			result: map[string]any{"is_error": true, "api_error": "tls_untrusted_ca", "result": "the text"},
			want:   model.ErrCredentialsUnavailable,
			says:   "claude failed with the server's credentials (tls_untrusted_ca)",
		},
		{
			name:   "a request the API refuses",
			result: map[string]any{"is_error": true, "api_error_status": 400, "result": "the text"},
			want:   model.ErrFailed,
			says:   "claude failed (status 400)",
		},
		{
			name:   "a rate limit",
			result: map[string]any{"is_error": true, "api_error_status": 429, "api_error": "rate_limit", "result": "the text"},
			want:   model.ErrFailed,
			says:   "claude failed (status 429, rate_limit)",
		},
		{
			name:   "an error of the API",
			result: map[string]any{"is_error": true, "api_error_status": 500, "result": "the text"},
			want:   model.ErrFailed,
			says:   "status 500",
		},
		{
			name:   "a busy API",
			result: map[string]any{"is_error": true, "api_error_status": 529, "result": "the text"},
			want:   model.ErrFailed,
			says:   "status 529",
		},
		{
			name:   "a run past its turns",
			result: map[string]any{"is_error": true, "subtype": "error_max_turns"},
			want:   model.ErrFailed,
			says:   "claude failed (error_max_turns)",
		},
		{
			name:   "an error of its own",
			result: map[string]any{"is_error": false, "subtype": "error_during_execution"},
			want:   model.ErrFailed,
			says:   "claude failed (error_during_execution)",
		},
		{
			name:   "an error without a code",
			result: map[string]any{"is_error": true, "result": "the text"},
			want:   model.ErrFailed,
			says:   "claude failed (no code given)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeClaude(t)
			f.printResult(tt.result)

			resp, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping"})

			require.ErrorIs(t, err, tt.want)
			require.NotErrorIs(t, err, model.ErrUnavailable, "only the work that runs with the server's credentials waits")
			assert.Contains(t, err.Error(), tt.says)
			assert.NotContains(t, err.Error(), "the text", "the error never holds the text of the result")
			assert.Equal(t, model.Response{}, resp)
		})
	}
}

func TestCompleteSaysWhenClaudeIsTooOldForItsOptions(t *testing.T) {
	f := newFakeClaude(t)
	f.write("stderr", "error: unknown option '--safe-mode'\n(Did you mean --verbose?)\n")
	f.print("", 1)

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrUnavailable)
	assert.Contains(t, err.Error(), "claude does not know the option --safe-mode: update it")
}

func TestCompleteSaysNothingOfWhatClaudePrintsOnItsErrors(t *testing.T) {
	f := newFakeClaude(t)
	f.write("stderr", "something about the prompt\n")
	f.print("", 1)

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrFailed)
	assert.NotContains(t, err.Error(), "the prompt")
}

func TestCompleteReadsOnlyTheStartOfWhatClaudePrintsOnItsErrors(t *testing.T) {
	f := newFakeClaude(t)
	f.write("stderr", strings.Repeat("a long trace\n", 1000)+"error: unknown option '--safe-mode'\n")
	f.print("", 1)

	_, err := newModel(t, f, haiku, secrettest.NewFake(nil), serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrFailed)
}
