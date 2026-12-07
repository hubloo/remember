package person_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/transport"
)

func TestTheAdministrationListsThePeopleByNameWithTheirMachines(t *testing.T) {
	f := withOwner(t, newFixture(t))
	local, err := f.people.Local(t.Context())
	require.NoError(t, err)
	zoe := joined(t, f, "zoe", "her laptop")
	laptop := joined(t, f, "", "laptop")
	removed := joined(t, f, "", "old desktop")
	desktop := joined(t, f, "", "desktop")
	grace, err := f.people.CreateCode(t.Context(), "grace")
	require.NoError(t, err)
	require.NoError(t, f.people.RemoveMachine(t.Context(), removed.Machine.ID))

	listed, err := f.people.List(t.Context())

	require.NoError(t, err)
	require.Len(t, listed, 3)
	ada := listed[0]
	assert.Equal(t, "ada", ada.Person.Name)
	require.Len(t, ada.Machines, 3)
	assert.Equal(t, local.ID, ada.Machines[0].ID)
	assert.Equal(t, []person.Machine{laptop.Machine, desktop.Machine}, ada.Machines[1:])
	assert.Equal(t, person.Paired{Person: grace.Person}, listed[1], "a person without a machine yet")
	assert.Equal(t, person.Paired{Person: zoe.Person, Machines: []person.Machine{zoe.Machine}}, listed[2])
}

func TestTheAdministrationFindsAPersonByName(t *testing.T) {
	f := withOwner(t, newFixture(t))
	grace := joined(t, f, "grace", "laptop")

	found, err := f.people.Find(t.Context(), "grace")

	require.NoError(t, err)
	assert.Equal(t, grace.Person, found)
	_, err = f.people.Find(t.Context(), "zoe")
	require.ErrorIs(t, err, person.ErrPersonNotFound)
}

func TestTheMachineOfTheServerIsNotRemoved(t *testing.T) {
	f := withOwner(t, newFixture(t))
	local, err := f.people.Local(t.Context())
	require.NoError(t, err)

	err = f.people.RemoveMachine(t.Context(), local.ID)

	require.ErrorIs(t, err, person.ErrInvalidArgument)
	again, err := f.people.Local(t.Context())
	require.NoError(t, err)
	assert.Equal(t, local, again)
	listed, err := f.people.List(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed[0].Machines, 1)
}

func TestAMachineIsRemovedOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	laptop := joined(t, f, "", "laptop")
	require.NoError(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID))
	assert.Contains(t, f.logs.String(), "removed a machine")

	require.ErrorIs(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID), person.ErrMachineNotFound)
	require.ErrorIs(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID+1), person.ErrMachineNotFound)
}

func TestRemovingAMachineForgetsTheCredentialsItGaveAndRunsTheWorkTheyHeld(t *testing.T) {
	released := &releases{}
	f := withOwner(t, newFixture(t, func(o *person.Options) { o.Releaser = released }))
	laptop := joined(t, f, "", "laptop")
	desktop := joined(t, f, "", "desktop")
	for _, m := range []person.Machine{laptop.Machine, desktop.Machine} {
		_, err := f.db.ExecContext(t.Context(), "INSERT INTO person_credentials (person_id, agent, machine_id, sealed, set_at) "+
			"VALUES (?, ?, ?, x'00', 0)", m.PersonID, "agent-of-"+m.Name, m.ID)
		require.NoError(t, err)
	}

	require.NoError(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID))

	assert.Zero(t, f.count(t, "SELECT count(*) FROM person_credentials WHERE machine_id = ?", laptop.Machine.ID))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM person_credentials WHERE machine_id = ?", desktop.Machine.ID),
		"another machine keeps those it gave")
	assert.Equal(t, []int64{laptop.Machine.PersonID}, released.people)
}

// releases records the people whose work held the directory released.
type releases struct {
	people []int64
}

func (r *releases) ReleaseHeld(person int64) {
	r.people = append(r.people, person)
}

func TestAMachineRemovedIsRefusedAtOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	laptop := joined(t, f, "", "laptop")
	_, err := f.people.ByKey(t.Context(), laptop.Machine.PublicKey)
	require.NoError(t, err)

	require.NoError(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID))

	_, err = f.people.ByKey(t.Context(), laptop.Machine.PublicKey)
	require.ErrorIs(t, err, transport.ErrUnknownMachine)
}

func TestAKeyRemovedNeverPairsAgain(t *testing.T) {
	f := withOwner(t, newFixture(t))
	laptop := joined(t, f, "", "laptop")
	require.NoError(t, f.people.RemoveMachine(t.Context(), laptop.Machine.ID))
	again := newJoining(t, pendingCode(t, f))
	again.PublicKey, again.ProvedKey = laptop.Machine.PublicKey, laptop.Machine.PublicKey

	_, err := f.people.Join(t.Context(), again)

	require.ErrorIs(t, err, person.ErrPairingRefused)
	require.ErrorIs(t, err, person.ErrKeyRegistered)
}

func TestTheDirectorySaysWhatFailed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	require.NoError(t, f.db.Close())

	_, err := f.people.List(t.Context())
	require.ErrorContains(t, err, "list the people")
	_, err = f.people.Find(t.Context(), "ada")
	require.ErrorContains(t, err, "find a person")
	require.ErrorContains(t, f.people.RemoveMachine(t.Context(), 1), "remove a machine")
}

func TestTheListFailsWithItsMachines(t *testing.T) {
	m := newMocked(t)
	m.persons.EXPECT().List(mock.Anything).Return([]person.Person{{ID: 1, Name: "ada"}}, nil)
	m.machines.EXPECT().List(mock.Anything).Return(nil, errFailure)

	_, err := m.people.List(t.Context())

	require.ErrorIs(t, err, errFailure)
}
