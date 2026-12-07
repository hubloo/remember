// Package modeltest is the contract every model.Model passes.
package modeltest

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/model"
)

// Subject is a model under test and the provider behind it, which the contract scripts. Each
// script holds from then on, for every call.
type Subject struct {
	// Model is the model under test, whose provider has received nothing yet.
	Model model.Model
	// DefaultEffort is the effort the model gives a request that names none: the effort of its
	// spec, or empty for a model that passes each request on as it came.
	DefaultEffort model.Effort
	// Answer has the provider answer text, with usage. A text that is a JSON object answers a
	// request with a schema too, as the value that follows it.
	Answer func(text string, usage model.Usage)
	// Refuse has the provider refuse to answer.
	Refuse func()
	// Truncate has the provider stop its answer at the maximum output tokens.
	Truncate func()
	// Overflow has the provider refuse a prompt over what the model reads at once.
	Overflow func()
	// Reject has the provider refuse the credentials it is called with.
	Reject func()
	// Person is a person who gave credentials of their own for the provider, with which the model
	// runs their work.
	Person int64
	// Fail has the provider answer an error of its API.
	Fail func()
	// Hang has the provider never answer.
	Hang func()
	// Received returns the last request the provider received, and false when it received none.
	Received func() (Received, bool)
}

// Received is a request as the provider received it.
type Received struct {
	System string
	Prompt string
	// MaxOutputTokens is zero when the request left the bound to the provider.
	MaxOutputTokens int
	// Schema is nil when the request asked for free text.
	Schema json.RawMessage
	// Effort is the effort the provider was asked to think at.
	Effort model.Effort
}

// schema is the schema of the requests that ask for one.
const schema = `{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`

// Run runs the contract against the subjects open returns, each one new.
func Run(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	t.Run("answers the text of the provider with its usage", func(t *testing.T) {
		s := open(t)
		usage := model.Usage{InputTokens: 12, OutputTokens: 5, CacheReadTokens: 3, CacheWriteTokens: 2}
		s.Answer("pong", usage)

		resp, err := s.Model.Complete(t.Context(), model.Request{System: "Answer in one word.", Prompt: "ping"})

		require.NoError(t, err)
		assert.Equal(t, model.Response{Text: "pong", Usage: usage}, resp)
	})

	t.Run("sends the instructions and the prompt as they are", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})
		req := model.Request{
			System: "Answer in one word.\nNever more.",
			Prompt: "Où est la recette du « gâteau » ?\n\n<message>\n  ping\n</message>\n",
		}

		_, err := s.Model.Complete(t.Context(), req)

		require.NoError(t, err)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.Equal(t, req.System, got.System)
		assert.Equal(t, req.Prompt, got.Prompt)
	})

	t.Run("sends the maximum output tokens", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", MaxOutputTokens: 256})

		require.NoError(t, err)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.Equal(t, 256, got.MaxOutputTokens)
	})

	t.Run("leaves the maximum output tokens to the provider without one", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.NoError(t, err)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.Zero(t, got.MaxOutputTokens)
	})

	t.Run("sends the effort of the request", func(t *testing.T) {
		for _, effort := range model.Efforts() {
			s := open(t)
			s.Answer("pong", model.Usage{})

			_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", Effort: effort})

			require.NoError(t, err)
			got, ok := s.Received()
			require.True(t, ok, "the provider received the request")
			assert.Equal(t, effort, got.Effort)
		}
	})

	t.Run("sends a request that names no effort at the default effort", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.NoError(t, err)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.Equal(t, s.DefaultEffort, got.Effort)
	})

	t.Run("sends the schema and answers the value that follows it", func(t *testing.T) {
		s := open(t)
		s.Answer(`{"answer": "pong"}`, model.Usage{})

		resp, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", Schema: json.RawMessage(schema)})

		require.NoError(t, err)
		assert.JSONEq(t, `{"answer":"pong"}`, resp.Text)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.JSONEq(t, schema, string(got.Schema))
	})

	t.Run("asks for free text without a schema", func(t *testing.T) {
		s := open(t)
		s.Answer(`{"answer": "pong"}`, model.Usage{})

		resp, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.NoError(t, err)
		assert.JSONEq(t, `{"answer":"pong"}`, resp.Text)
		got, ok := s.Received()
		require.True(t, ok, "the provider received the request")
		assert.Nil(t, got.Schema)
	})

	t.Run("a refusal is ErrRefused", func(t *testing.T) {
		s := open(t)
		s.Refuse()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.ErrorIs(t, err, model.ErrRefused)
	})

	t.Run("an answer cut short is ErrTruncated", func(t *testing.T) {
		s := open(t)
		s.Truncate()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", MaxOutputTokens: 1})

		require.ErrorIs(t, err, model.ErrTruncated)
	})

	t.Run("a prompt over what the model reads is ErrPromptTooLong", func(t *testing.T) {
		s := open(t)
		s.Overflow()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.ErrorIs(t, err, model.ErrPromptTooLong)
		assert.NotErrorIs(t, err, model.ErrFailed, "a shorter prompt passes where the same fails again")
	})

	t.Run("credentials of the server the provider refuses hold the work that runs with them alone", func(t *testing.T) {
		s := open(t)
		s.Reject()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.ErrorIs(t, err, model.ErrCredentialsRefused)
		require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
		assert.NotErrorIs(t, err, model.ErrUnavailable, "the work of the people with their own goes on")
	})

	t.Run("credentials of a person the provider refuses hold their work alone", func(t *testing.T) {
		s := open(t)
		s.Reject()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", Person: s.Person})

		require.ErrorIs(t, err, model.ErrCredentialsRefused)
		require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
		assert.NotErrorIs(t, err, model.ErrUnavailable, "the work of the other people goes on")
	})

	t.Run("an error of the API is ErrFailed", func(t *testing.T) {
		s := open(t)
		s.Fail()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})

		require.ErrorIs(t, err, model.ErrFailed)
	})

	t.Run("no answer within the timeout is ErrTimeout", func(t *testing.T) {
		s := open(t)
		s.Hang()

		_, err := s.Model.Complete(t.Context(), model.Request{Prompt: "ping", Timeout: 200 * time.Millisecond})

		require.ErrorIs(t, err, model.ErrTimeout)
	})

	t.Run("a context that ends first ends the call with its error", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := s.Model.Complete(ctx, model.Request{Prompt: "ping"})

		require.ErrorIs(t, err, context.Canceled)
		assert.NotErrorIs(t, err, model.ErrTimeout)
	})

	t.Run("a request it cannot send reaches nothing", func(t *testing.T) {
		for _, req := range []model.Request{
			{Prompt: " ", MaxOutputTokens: -1},
			{Prompt: "ping", Effort: "xhigh"},
		} {
			s := open(t)
			s.Answer("pong", model.Usage{})

			_, err := s.Model.Complete(t.Context(), req)

			require.ErrorIs(t, err, model.ErrInvalidRequest)
			_, received := s.Received()
			assert.False(t, received, "the provider received nothing")
		}
	})

	t.Run("answers calls at once", func(t *testing.T) {
		s := open(t)
		s.Answer("pong", model.Usage{})
		const calls = 4
		texts := make([]string, calls)
		errs := make([]error, calls)
		var wg sync.WaitGroup
		for i := range calls {
			wg.Go(func() {
				var resp model.Response
				resp, errs[i] = s.Model.Complete(t.Context(), model.Request{Prompt: "ping"})
				texts[i] = resp.Text
			})
		}
		wg.Wait()

		for i := range calls {
			require.NoError(t, errs[i])
			assert.Equal(t, "pong", texts[i])
		}
	})
}
