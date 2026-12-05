package session_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
)

var last = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)

func TestAnEndIsDueOnceAskedOrAfterTheSilence(t *testing.T) {
	s := session.Session{Last: last, TurnsReceived: 4}
	assert.False(t, s.EndDue(last.Add(session.Silence-time.Second)))
	assert.True(t, s.EndDue(last.Add(session.Silence)))
	s.EndAsked = 4
	assert.True(t, s.EndDue(last))
}

func TestAnEndIsNotDueWithoutATurnSinceTheLastOne(t *testing.T) {
	s := session.Session{Last: last, TurnsReceived: 4, TurnsEnded: 4, EndAsked: 4}
	assert.False(t, s.EndDue(last.Add(session.Silence)))
	s.TurnsReceived = 5
	assert.True(t, s.EndDue(last))
}

func TestAnEndCoversUpToTheLargerOfTheEndAskedAndTheTurnsReceived(t *testing.T) {
	assert.Equal(t, 4, session.Session{TurnsReceived: 4}.EndCovers())
	assert.Equal(t, 6, session.Session{TurnsReceived: 4, EndAsked: 6}.EndCovers())
	assert.Equal(t, 5, session.Session{TurnsReceived: 5, EndAsked: 3}.EndCovers())
}

func TestAnEndNeedsItsSessionAndItsTurnCount(t *testing.T) {
	key := records.SessionKey{Agent: "claude-code", ID: "s1"}
	require.NoError(t, session.End{Session: key, TurnCount: 1}.Validate())
	require.ErrorIs(t, session.End{Session: key}.Validate(), session.ErrInvalidEnd)
	require.ErrorIs(t, session.End{TurnCount: 2}.Validate(), session.ErrInvalidEnd)
}
