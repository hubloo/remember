package journal_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
)

func trace() journal.Trace {
	start := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	return journal.Trace{
		Session:   records.SessionKey{Agent: journal.ClaudeCode, ID: "s1"},
		Turn:      1,
		StartedAt: start,
		EndedAt:   start.Add(time.Minute),
	}
}

func TestATraceOfAKnownAgentIsValid(t *testing.T) {
	require.NoError(t, trace().Validate())
	noStart := trace()
	noStart.StartedAt = time.Time{}
	require.NoError(t, noStart.Validate())
}

func TestATraceThatIsNotValidAsItIsIsRefused(t *testing.T) {
	cases := map[string]func(t *journal.Trace){
		"no session":       func(t *journal.Trace) { t.Session.ID = " " },
		"turn 0":           func(t *journal.Trace) { t.Turn = 0 },
		"no end":           func(t *journal.Trace) { t.EndedAt = time.Time{} },
		"end before start": func(t *journal.Trace) { t.EndedAt = t.StartedAt.Add(-time.Second) },
	}
	for name, change := range cases {
		tr := trace()
		change(&tr)
		assert.ErrorIs(t, tr.Validate(), journal.ErrInvalidTrace, name)
	}
}

func TestATraceOfAnAgentTheServerDoesNotKnowIsNeitherTakenNorRefused(t *testing.T) {
	tr := trace()
	tr.Session.Agent = "codex"
	err := tr.Validate()
	require.ErrorIs(t, err, journal.ErrUnknownAgent)
	assert.NotErrorIs(t, err, journal.ErrInvalidTrace)
}
