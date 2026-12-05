package hook_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

const recapText = "# Memory (Remember)\n\n## This project\n- The service listens on a Unix socket only.  #88123\n"

func TestSessionStartPrintsTheRecapOfTheProject(t *testing.T) {
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{Text: recapText, BuiltAt: timestamppb.New(now)})

	added := m.start()

	assert.Equal(t, recapText, added)
	require.Len(t, m.server.recapAsked, 1)
	assert.Equal(t, "github.com/golang/go", m.server.recapAsked[0].GetProject().GetKey())
	assert.Equal(t, "github.com/golang", m.server.recapAsked[0].GetProject().GetOrganization())
	assert.Equal(t, "go", m.server.recapAsked[0].GetProject().GetName())
}

func TestSessionStartPrintsNothingWithoutServerNorRecapKept(t *testing.T) {
	m := newMachine(t)
	require.NoError(t, os.Remove(m.home.Socket()))

	assert.Empty(t, m.run("session-start", m.event("SessionStart", nil)))
}

func TestSessionStartPrintsNothingForAnEmptyRecap(t *testing.T) {
	m := newMachine(t)
	m.server.answerRecap(&rememberv1.GetRecapResponse{BuiltAt: timestamppb.New(now)})
	assert.Empty(t, m.start())

	require.NoError(t, os.Remove(m.home.Socket()))
	assert.Empty(t, m.start(), "an empty recap kept prints nothing either")
}
