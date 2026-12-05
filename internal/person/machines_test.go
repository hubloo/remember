package person_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheMachinesOfAPersonAreNamedForTheRecap(t *testing.T) {
	f := withOwner(t, newFixture(t))
	local, err := f.people.Local(t.Context())
	require.NoError(t, err)
	laptop := joined(t, f, "", "laptop")
	removed := joined(t, f, "", "old desktop")
	grace := joined(t, f, "grace", "her laptop")
	require.NoError(t, f.people.RemoveMachine(t.Context(), removed.Machine.ID))

	names, err := f.people.Names(t.Context(), local.PersonID)

	require.NoError(t, err)
	assert.Equal(t, map[int64]string{local.ID: "server", laptop.Machine.ID: "laptop"}, names)
	names, err = f.people.Names(t.Context(), grace.Person.ID)
	require.NoError(t, err)
	assert.Equal(t, map[int64]string{grace.Machine.ID: "her laptop"}, names)
	names, err = f.people.Names(t.Context(), grace.Person.ID+1)
	require.NoError(t, err)
	assert.Empty(t, names)
}

func TestTheNamesOfTheMachinesSayWhatFailed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	require.NoError(t, f.db.Close())

	_, err := f.people.Names(t.Context(), 1)

	require.ErrorContains(t, err, "name the machines of a person")
}
