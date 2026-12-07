package model_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/model"
)

func TestRolesListsFastThenStrong(t *testing.T) {
	assert.Equal(t, []model.Role{model.Fast, model.Strong}, model.Roles())
}

func TestValidateAcceptsAFullRequest(t *testing.T) {
	req := model.Request{
		System:          "Answer in one word.",
		Prompt:          "ping",
		MaxOutputTokens: 64,
		Schema:          json.RawMessage(` {"type":"object"}`),
		Effort:          model.EffortHigh,
		Timeout:         time.Second,
		Person:          3,
	}

	require.NoError(t, req.Validate())
}

func TestEffortsGoFromTheLeastToTheMost(t *testing.T) {
	assert.Equal(t, []model.Effort{model.EffortLow, model.EffortMedium, model.EffortHigh}, model.Efforts())
}

func TestDefaultEffortIsLowForFastAndMediumForStrong(t *testing.T) {
	assert.Equal(t, model.EffortLow, model.DefaultEffort(model.Fast))
	assert.Equal(t, model.EffortMedium, model.DefaultEffort(model.Strong))
	assert.Empty(t, model.DefaultEffort("medium"))
}

func TestValidateAcceptsEveryEffort(t *testing.T) {
	for _, effort := range model.Efforts() {
		require.NoError(t, model.Request{Prompt: "ping", Effort: effort}.Validate())
	}
}

func TestValidateAcceptsAPromptAlone(t *testing.T) {
	require.NoError(t, model.Request{Prompt: "ping"}.Validate())
}

func TestValidateRefusesWhatCannotBeSent(t *testing.T) {
	tests := []struct {
		name string
		req  model.Request
		says string
	}{
		{"no prompt", model.Request{System: "Answer."}, "the prompt is empty"},
		{"a blank prompt", model.Request{Prompt: " \n\t"}, "the prompt is empty"},
		{"a negative bound", model.Request{Prompt: "ping", MaxOutputTokens: -1}, "maximum output tokens"},
		{"a negative timeout", model.Request{Prompt: "ping", Timeout: -time.Second}, "timeout"},
		{"a schema that is not JSON", model.Request{Prompt: "ping", Schema: json.RawMessage(`{"type":`)}, "schema"},
		{"a schema that is not an object", model.Request{Prompt: "ping", Schema: json.RawMessage(`["type"]`)}, "schema"},
		{"an empty schema", model.Request{Prompt: "ping", Schema: json.RawMessage{}}, "schema"},
		{"an effort of another vocabulary", model.Request{Prompt: "ping", Effort: "xhigh"}, `the effort "xhigh" is none of low, medium, high`},
		{"a negative person", model.Request{Prompt: "ping", Person: -1}, "the person is negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.Validate()

			require.ErrorIs(t, err, model.ErrInvalidRequest)
			assert.Contains(t, err.Error(), tt.says)
		})
	}
}

func TestCallTimeoutIsTheTimeoutOfTheRequest(t *testing.T) {
	assert.Equal(t, 3*time.Second, model.Request{Timeout: 3 * time.Second}.CallTimeout())
}

func TestCallTimeoutDefaultsWithoutOne(t *testing.T) {
	assert.Equal(t, model.DefaultTimeout, model.Request{}.CallTimeout())
}

func TestErrorsReadAsTheirCodes(t *testing.T) {
	codes := map[error]string{
		model.ErrInvalidRequest:         "MODEL_INVALID_REQUEST",
		model.ErrUnavailable:            "MODEL_UNAVAILABLE",
		model.ErrFailed:                 "MODEL_FAILED",
		model.ErrTimeout:                "MODEL_TIMEOUT",
		model.ErrRefused:                "MODEL_REFUSED",
		model.ErrTruncated:              "MODEL_TRUNCATED",
		model.ErrCredentialsUnavailable: "MODEL_CREDENTIALS_UNAVAILABLE",
		model.ErrCredentialsRefused:     "MODEL_CREDENTIALS_REFUSED",
	}
	for err, code := range codes {
		assert.EqualError(t, err, code)
	}
}
