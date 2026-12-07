package claudecode_test

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/model/claudecode"
	"github.com/hubloo/remember/internal/secret"
	"github.com/hubloo/remember/internal/secret/secrettest"
)

// somebody is the person whose work the requests of these tests do.
const somebody = 7

// providerKeys hold the key of the provider of the server.
func providerKeys() secret.Reader {
	return secrettest.NewFake(map[string]string{"claude": "sk-of-the-provider"})
}

// theirs are credentials a person gives.
func theirs(baseURL string) credential.Kept {
	return credential.Kept{
		Credentials: credential.Credentials{Key: "sk-of-the-person", BaseURL: baseURL},
		SetAt:       time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC),
	}
}

// withGateway is the spec of the fast model, its provider with a base URL of its own.
func withGateway(t *testing.T) model.Spec {
	t.Helper()
	spec := haiku
	spec.Settings = settingsOf(t, "base_url: https://gateway.example.com\n")
	return spec
}

func TestCompleteRunsTheWorkOfAPersonWithTheirCredentials(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))
	env := serverEnv(t, "ANTHROPIC_API_KEY=sk-of-the-server", "ANTHROPIC_AUTH_TOKEN=token-of-the-server",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth-of-the-server", "CLAUDE_CODE_USE_BEDROCK=1",
		"ANTHROPIC_BASE_URL=https://server.example.com", "ANTHROPIC_CUSTOM_HEADERS=X-Gateway: secret-of-the-server")

	_, err := newModelFor(t, f, withGateway(t), providerKeys(), p, env).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.NoError(t, err)
	got, settings := f.env(), f.settings()
	assert.Equal(t, "sk-of-the-person", got["REMEMBER_MODEL_KEY"])
	helper := exec.CommandContext(t.Context(), "/bin/sh", "-c", settings.APIKeyHelper)
	helper.Env = []string{"REMEMBER_MODEL_KEY=" + got["REMEMBER_MODEL_KEY"]}
	printed, err := helper.Output()
	require.NoError(t, err)
	assert.Equal(t, "sk-of-the-person", string(printed), "the helper of the key prints theirs")
	assert.Equal(t, "https://their-gateway.example.com", got["ANTHROPIC_BASE_URL"])
	assert.Equal(t, "https://their-gateway.example.com", settings.Env["ANTHROPIC_BASE_URL"])
	assert.NotContains(t, got, "ANTHROPIC_CUSTOM_HEADERS", "the headers of the server never reach their address")
	assert.Contains(t, settings.Env, "ANTHROPIC_CUSTOM_HEADERS")
	assert.Empty(t, settings.Env["ANTHROPIC_CUSTOM_HEADERS"])
	for _, name := range claudecode.CredentialVariables() {
		assert.NotContains(t, got, name, "their key is the one credential")
		assert.Contains(t, settings.Env, name, "the settings of the account cannot set %s", name)
		assert.Empty(t, settings.Env[name], "the settings of the account cannot set %s", name)
	}
	for _, arg := range f.args() {
		assert.NotContains(t, arg, "sk-of-the-person", "their key is in no argument")
	}
	assert.Equal(t, []string{credential.ClaudeCode}, p.asked, "the credentials of the agent claude-code")
	failed, worked := p.told()
	assert.Empty(t, failed)
	assert.Empty(t, worked, "credentials that never failed have nothing to forget")
}

func TestCompleteRunsTheCredentialsOfAPersonWithoutABaseURLAtTheDefaultOfClaude(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs(""))

	_, err := newModelFor(t, f, withGateway(t), providerKeys(), p, serverEnv(t, "ANTHROPIC_BASE_URL=https://server.example.com")).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.NoError(t, err)
	assert.NotContains(t, f.env(), "ANTHROPIC_BASE_URL", "the base URL of the server's provider goes with its key")
	settings := f.settings()
	assert.Contains(t, settings.Env, "ANTHROPIC_BASE_URL", "the settings of the account cannot set it")
	assert.Empty(t, settings.Env["ANTHROPIC_BASE_URL"])
	assert.Equal(t, "sk-of-the-person", f.env()["REMEMBER_MODEL_KEY"])
}

func TestCompleteRunsTheWorkOfOthersWithTheServersOwnCredentials(t *testing.T) {
	for _, other := range []int64{0, 8} {
		t.Run(fmt.Sprintf("person %d", other), func(t *testing.T) {
			f := newFakeClaude(t)
			f.succeed("pong", model.Usage{})
			p := newPeople()
			p.give(theirs("https://their-gateway.example.com"))

			_, err := newModelFor(t, f, withGateway(t), providerKeys(), p, serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping", Person: other})

			require.NoError(t, err)
			assert.Equal(t, "sk-of-the-provider", f.env()["REMEMBER_MODEL_KEY"])
			assert.Equal(t, "https://gateway.example.com", f.env()["ANTHROPIC_BASE_URL"])
		})
	}
}

func TestCompleteHoldsTheWorkOfAPersonWhoseCredentialsTheProviderRefuses(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]any
		says   string
	}{
		{"a key refused", map[string]any{"is_error": true, "api_error_status": 401}, "status 401"},
		{"no credit left", map[string]any{"is_error": true, "api_error_status": 402}, "status 402"},
		{"a key not allowed", map[string]any{"is_error": true, "api_error_status": 403}, "status 403"},
		{"no credential", map[string]any{"is_error": true, "api_error": "no_credential"}, "no_credential"},
		{"a billing error", map[string]any{"is_error": true, "api_error": "billing_error"}, "billing_error"},
		{"an authentication failed", map[string]any{"is_error": true, "api_error": "authentication_failed"}, "authentication_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeClaude(t)
			tt.result["result"] = "the text"
			f.printResult(tt.result)
			p := newPeople()
			p.give(theirs(""))

			_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

			require.ErrorIs(t, err, model.ErrCredentialsRefused)
			require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
			require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the others goes on")
			assert.Contains(t, err.Error(), tt.says)
			assert.Contains(t, err.Error(), "with the credentials of the person")
			assert.NotContains(t, err.Error(), "the text")
			failed, worked := p.told()
			assert.Equal(t, []told{{somebody, credential.FailureRefused}}, failed)
			assert.Empty(t, worked)
		})
	}
}

func TestCompleteHoldsTheWorkOfAPersonWhoseProviderIsOutOfReach(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]any
		why    credential.Failure
	}{
		{"a model their provider does not know", map[string]any{"is_error": true, "api_error_status": 404}, credential.FailureModelNotFound},
		{"a model not found", map[string]any{"is_error": true, "api_error": "model_not_found"}, credential.FailureModelNotFound},
		{"an address that cannot be reached", map[string]any{"is_error": true, "api_error": "connection_failed"}, credential.FailureUnreachable},
		{"a certificate not trusted", map[string]any{"is_error": true, "api_error": "tls_untrusted_ca"}, credential.FailureUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeClaude(t)
			f.printResult(tt.result)
			p := newPeople()
			p.give(theirs("https://their-gateway.example.com"))

			_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

			require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
			require.NotErrorIs(t, err, model.ErrCredentialsRefused, "the provider did not refuse them")
			require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the others goes on")
			failed, worked := p.told()
			assert.Equal(t, []told{{somebody, tt.why}}, failed, "recorded with why")
			assert.Empty(t, worked)
		})
	}
}

func TestCompleteHoldsTheWorkOfAPersonWhoseAPIGivesNoAnswerInTime(t *testing.T) {
	f := newFakeClaude(t)
	f.hang()
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody, Timeout: 100 * time.Millisecond})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable, "their next calls fail at once, the places of the model free")
	require.ErrorIs(t, err, model.ErrTimeout)
	require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the others goes on")
	assert.Contains(t, err.Error(), "claude gave no answer within 100ms with the credentials of the person")
	failed, worked := p.told()
	assert.Equal(t, []told{{somebody, credential.FailureTimeout}}, failed)
	assert.Empty(t, worked)
}

func TestCompleteRecordsNoFailureOfAPersonForACallTheirWorkCancelled(t *testing.T) {
	f := newFakeClaude(t)
	f.hang()
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(ctx, model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, model.ErrCredentialsUnavailable)
	failed, _ := p.told()
	assert.Empty(t, failed, "the deadline of the work, not of the call")
}

func TestCompleteFailsAsUsualWithTheCredentialsOfAPerson(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]any
		want   error
	}{
		{"an error of the API", map[string]any{"is_error": true, "api_error_status": 500}, model.ErrFailed},
		{"a refusal of the model", map[string]any{"is_error": true, "stop_reason": "refusal"}, model.ErrRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeClaude(t)
			f.printResult(tt.result)
			p := newPeople()
			p.give(theirs(""))

			_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

			require.ErrorIs(t, err, tt.want)
			require.NotErrorIs(t, err, model.ErrCredentialsUnavailable)
			failed, worked := p.told()
			assert.Empty(t, failed)
			assert.Empty(t, worked)
		})
	}
}

func TestCompleteSendsNothingWithCredentialsThatFailedLately(t *testing.T) {
	for _, why := range []credential.Failure{credential.FailureRefused, credential.FailureUnreachable, credential.FailureUnsealable} {
		t.Run(string(why), func(t *testing.T) {
			f := newFakeClaude(t)
			f.succeed("pong", model.Usage{})
			p := newPeople()
			held := credential.Kept{FailedAt: time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC), Failure: why, Held: true}
			p.give(held)

			_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
				Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

			require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
			if why == credential.FailureRefused {
				require.ErrorIs(t, err, model.ErrCredentialsRefused)
			} else {
				require.NotErrorIs(t, err, model.ErrCredentialsRefused)
			}
			assert.Contains(t, err.Error(), "2026-03-02T11:00:00Z")
			assert.Contains(t, err.Error(), string(why))
			assert.False(t, f.ran(), "claude did not run, not even with the server's own credentials")
			assert.Empty(t, p.checked, "nor was their base URL resolved")
			failed, worked := p.told()
			assert.Empty(t, failed, "a failure is recorded once, when it happens")
			assert.Empty(t, worked)
		})
	}
}

func TestCompleteForgetsTheFailuresOfCredentialsThatWorkAgain(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	again := theirs("")
	again.FailedAt, again.Failure = time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC), credential.FailureUnreachable
	p.give(again)

	resp, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.NoError(t, err)
	assert.Equal(t, "pong", resp.Text)
	failed, worked := p.told()
	assert.Empty(t, failed)
	assert.Equal(t, []int64{somebody}, worked)
}

func TestCompleteKeepsWhatTheProviderSaidWhenItCannotBeRecorded(t *testing.T) {
	t.Run("a refusal", func(t *testing.T) {
		f := newFakeClaude(t)
		f.printResult(map[string]any{"is_error": true, "api_error_status": 401})
		p := newPeople()
		p.give(theirs(""))
		p.failure = errors.New("the database is closed")

		_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
			Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

		require.ErrorIs(t, err, model.ErrCredentialsRefused)
		assert.NotContains(t, err.Error(), "the database is closed")
	})
	t.Run("an answer", func(t *testing.T) {
		f := newFakeClaude(t)
		f.succeed("pong", model.Usage{})
		p := newPeople()
		again := theirs("")
		again.FailedAt, again.Failure = time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC), credential.FailureRefused
		p.give(again)
		p.failure = errors.New("the database is closed")

		resp, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
			Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

		require.NoError(t, err)
		assert.Equal(t, "pong", resp.Text)
	})
}

func TestCompleteHoldsTheWorkOfAPersonWhoseCredentialsDoNotOpen(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(credential.Kept{SetAt: time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)})
	p.err = fmt.Errorf("open the credentials of claude-code: %w", secret.ErrUnsealable)

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, model.ErrUnavailable)
	assert.Contains(t, err.Error(), "they must give them again")
	assert.False(t, f.ran(), "claude did not run, not even with the server's own credentials")
	failed, _ := p.told()
	assert.Equal(t, []told{{somebody, credential.FailureUnsealable}}, failed, "status tells the person")
}

func TestCompleteIsUnavailableWhenTheCredentialsOfThePeopleCannotBeRead(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.err = errors.New("the database is closed")

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, model.ErrUnavailable)
	assert.False(t, f.ran(), "claude did not run")
}

func TestCompleteChecksTheBaseURLOfAPersonBeforeEachCall(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))
	m := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t))

	for range 2 {
		_, err := m.Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})
		require.NoError(t, err)
	}

	assert.Equal(t, []string{"https://their-gateway.example.com", "https://their-gateway.example.com"}, p.checked)
}

func TestCompleteHoldsTheWorkOfAPersonWhoseBaseURLLeadsToTheServer(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))
	p.unfit = fmt.Errorf("a base URL whose host resolves to an address of the networks of the server: %w", credential.ErrBaseURLRefused)

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.ErrorIs(t, err, credential.ErrBaseURLRefused)
	require.NotErrorIs(t, err, model.ErrCredentialsRefused, "the provider refused nothing")
	require.NotErrorIs(t, err, model.ErrUnavailable)
	assert.False(t, f.ran(), "claude did not run, not even with the server's own credentials")
	failed, _ := p.told()
	assert.Equal(t, []told{{somebody, credential.FailureBaseURLRefused}}, failed, "held as any failure of theirs")
}

func TestCompleteHoldsTheWorkOfAPersonWhoseBaseURLTheServerNoLongerTakes(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs("https://\uff11\uff12\uff17.0.0.1"))
	p.unfit = fmt.Errorf("a base URL whose host is not in ASCII: %w", credential.ErrInvalidBaseURL)

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	assert.False(t, f.ran())
	failed, _ := p.told()
	assert.Equal(t, []told{{somebody, credential.FailureBaseURLRefused}}, failed)
}

func TestCompleteHoldsTheWorkOfAPersonWhoseBaseURLDoesNotResolve(t *testing.T) {
	f := newFakeClaude(t)
	f.succeed("pong", model.Usage{})
	p := newPeople()
	p.give(theirs("https://their-gateway.example.com"))
	p.unfit = fmt.Errorf("a base URL whose host the server cannot resolve: %w", credential.ErrBaseURLUnresolved)

	_, err := newModelFor(t, f, haiku, providerKeys(), p, serverEnv(t)).
		Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})

	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, model.ErrCredentialsRefused)
	require.NotErrorIs(t, err, model.ErrUnavailable)
	assert.False(t, f.ran(), "claude did not run")
	failed, worked := p.told()
	assert.Equal(t, []told{{somebody, credential.FailureUnresolved}}, failed)
	assert.Empty(t, worked)
}

// clock is the time of a test, which moves when the test says.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// gated returns the model of haiku running f for the people of p with the keys k, on the clock c.
func gated(t *testing.T, f *fakeClaude, k secret.Reader, p *people, c *clock) model.Model {
	t.Helper()
	env := append(serverEnv(t), "FAKE_CLAUDE_DIR="+f.dir)
	m, err := claudecode.NewFactoryAt(config.Home{Dir: t.TempDir()}, k, p, zerolog.Nop(),
		func() (string, error) { return f.path, nil }, func() []string { return env }, c.Now).New(haiku)
	require.NoError(t, err)
	return m
}

func TestCompleteHoldsTheCallsWithTheServersCredentialsOnceTheyFail(t *testing.T) {
	f := newFakeClaude(t)
	f.printResult(map[string]any{"is_error": true, "api_error_status": 401})
	c := &clock{now: time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC)}
	p := newPeople()
	p.give(theirs(""))
	m := gated(t, f, providerKeys(), p, c)

	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping", Person: 8})

	require.ErrorIs(t, err, model.ErrCredentialsRefused)
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, model.ErrUnavailable, "the work of the people with their own goes on")
	assert.Contains(t, err.Error(), "with the server's credentials (status 401)")
	f.forgetRun()

	c.advance(credential.HoldFor(1) - time.Nanosecond)
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrCredentialsRefused)
	assert.Contains(t, err.Error(), "the server's credentials failed at 2026-03-02T11:00:00Z (REFUSED)")
	assert.False(t, f.ran(), "claude does not run with the server's credentials while they are held")

	f.succeed("pong", model.Usage{})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping", Person: somebody})
	require.NoError(t, err, "the work of a person with credentials of their own goes on")
	f.forgetRun()

	c.advance(time.Nanosecond)
	f.printResult(map[string]any{"is_error": true, "api_error": "connection_failed"})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	require.NotErrorIs(t, err, model.ErrCredentialsRefused)
	assert.True(t, f.ran(), "tried again once the hold is over")
	f.forgetRun()

	c.advance(credential.HoldFor(2) - time.Nanosecond)
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	assert.Contains(t, err.Error(), "(UNREACHABLE)")
	assert.False(t, f.ran(), "a second failure in a row holds them longer")

	c.advance(time.Nanosecond)
	f.succeed("pong", model.Usage{})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.NoError(t, err)
	f.printResult(map[string]any{"is_error": true, "api_error_status": 404})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrCredentialsUnavailable)
	f.forgetRun()
	c.advance(credential.HoldFor(1))
	f.succeed("pong", model.Usage{})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.NoError(t, err, "an answer forgot the failures before: the hold starts over")
	assert.True(t, f.ran())
	failed, _ := p.told()
	assert.Empty(t, failed, "the failures of the server's credentials are no person's")
}

func TestCompleteTriesTheServersCredentialsAgainOnceTheirKeyChanges(t *testing.T) {
	f := newFakeClaude(t)
	f.printResult(map[string]any{"is_error": true, "api_error_status": 401})
	c := &clock{now: time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC)}
	keys := secrettest.NewFake(map[string]string{"claude": "sk-of-the-provider"})
	m := gated(t, f, keys, newPeople(), c)
	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrCredentialsRefused)
	f.forgetRun()

	require.NoError(t, keys.Set(t.Context(), "claude", "sk-of-the-provider-renewed"))
	f.succeed("pong", model.Usage{})
	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.NoError(t, err)
	assert.True(t, f.ran(), "the key changed since they failed")
}

func TestCompleteHoldsNothingForFailuresOfEveryCall(t *testing.T) {
	f := newFakeClaude(t)
	f.printResult(map[string]any{"is_error": true, "api_error_status": 500})
	c := &clock{now: time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC)}
	m := gated(t, f, providerKeys(), newPeople(), c)
	_, err := m.Complete(t.Context(), model.Request{Prompt: "ping"})
	require.ErrorIs(t, err, model.ErrFailed)
	f.forgetRun()

	_, err = m.Complete(t.Context(), model.Request{Prompt: "ping"})

	require.ErrorIs(t, err, model.ErrFailed)
	assert.True(t, f.ran(), "an error of the API is no failure of the credentials")
}
