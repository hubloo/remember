package capture_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/capture"
)

func TestCheckSessionTakesTheIDsOfTheAgents(t *testing.T) {
	for _, session := range []string{
		"0b7e2a52-9d1c-4f3e-8a6b-2c4d6e8f0a1b",
		"rollout-2026-12-05T10.12.44",
		"a",
		strings.Repeat("a", 128),
	} {
		require.NoError(t, capture.CheckSession(session), session)
	}
}

func TestCheckSessionRefusesWhatCannotNameAQueue(t *testing.T) {
	for _, session := range []string{
		"",
		".",
		"..",
		".lock",
		"../outside",
		"a/b",
		`a\b`,
		"with space",
		"line\nbreak",
		strings.Repeat("a", 129),
	} {
		require.ErrorIs(t, capture.CheckSession(session), capture.ErrInvalidSession, session)
	}
}
