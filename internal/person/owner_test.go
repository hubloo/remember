package person_test

import (
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/person"
)

func TestTheFirstStartMakesTheOwnerAndTheMachineOfTheServer(t *testing.T) {
	f := newFixture(t)

	require.NoError(t, f.people.EnsureOwner(t.Context()))

	local, err := f.people.Local(t.Context())
	require.NoError(t, err)
	var owner int64
	var name, machine string
	var createdAt, joinedAt int64
	var key []byte
	require.NoError(t, f.db.QueryRowContext(t.Context(), `SELECT p.id, p.name, p.created_at, m.name,
		m.public_key, m.created_at FROM people p JOIN machines m ON m.person_id = p.id WHERE m.id = ?`,
		local.ID).Scan(&owner, &name, &createdAt, &machine, &key, &joinedAt))
	assert.Equal(t, owner, local.PersonID)
	assert.Equal(t, "ada", name)
	assert.Equal(t, "server", machine)
	assert.Nil(t, key, "the machine of the server proves no key")
	assert.Equal(t, start.UnixNano(), createdAt)
	assert.Equal(t, start.UnixNano(), joinedAt)
	assert.Contains(t, f.logs.String(), "made the owner and the machine of the server")
}

func TestTheOwnerIsMadeOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	first, err := f.people.Local(t.Context())
	require.NoError(t, err)
	f.logs.Reset()
	f.clock.Advance(time.Hour)

	require.NoError(t, f.people.EnsureOwner(t.Context()))

	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM people"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM machines"))
	again, err := f.people.Local(t.Context())
	require.NoError(t, err)
	assert.Equal(t, first, again)
	assert.Empty(t, f.logs.String(), "nothing made, nothing logged")
}

func TestTheOwnerStaysWhenTheAccountIsRenamed(t *testing.T) {
	f := withOwner(t, newFixture(t))
	first, err := f.people.Local(t.Context())
	require.NoError(t, err)
	renamed := person.New(f.repositories(), person.Options{
		Owner: person.Owner{Name: "grace", Machine: "renamed"}, Now: f.clock.Now,
	}, zerolog.Nop())

	require.NoError(t, renamed.EnsureOwner(t.Context()))

	local, err := renamed.Local(t.Context())
	require.NoError(t, err)
	assert.Equal(t, first, local)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM people"))
}

func TestAPersonWhoGoesByTheNameOfTheAccountBecomesTheOwner(t *testing.T) {
	f := newFixture(t)
	ada := sqlitetest.AddPerson(t, f.db, "ada")

	require.NoError(t, f.people.EnsureOwner(t.Context()))

	local, err := f.people.Local(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ada, local.PersonID)
}

func TestTheOwnerIsNamedAfterAnAccountAndAHost(t *testing.T) {
	for _, owner := range []person.Owner{
		{Name: "", Machine: "server"},
		{Name: "-ada", Machine: "server"},
		{Name: "ada", Machine: ""},
		{Name: "ada", Machine: strings.Repeat("a", person.MaxMachineNameLength+1)},
	} {
		f := newFixture(t, func(o *person.Options) { o.Owner = owner })

		err := f.people.EnsureOwner(t.Context())

		require.ErrorIs(t, err, person.ErrInvalidArgument, owner)
		_, err = f.people.Local(t.Context())
		require.ErrorIs(t, err, person.ErrNoOwner)
	}
}

func TestTheServerKnowsNoLocalMachineBeforeItsOwner(t *testing.T) {
	f := newFixture(t)

	_, err := f.people.Local(t.Context())

	require.ErrorIs(t, err, person.ErrNoOwner)
}

func TestTheLocalMachineIsReadOnce(t *testing.T) {
	f := withOwner(t, newFixture(t))
	// Another server process, as a later start, finds the owner its first start made.
	other := person.New(f.repositories(), person.Options{Owner: person.Owner{Name: "ada", Machine: "server"}}, zerolog.Nop())
	local, err := other.Local(t.Context())
	require.NoError(t, err)
	require.NoError(t, f.db.Close())

	again, err := other.Local(t.Context())

	require.NoError(t, err)
	assert.Equal(t, local, again)
}

func TestTheOwnerSaysWhatFailed(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, f.db.Close())

	require.ErrorContains(t, f.people.EnsureOwner(t.Context()), "make the owner")
	_, err := f.people.Local(t.Context())
	require.ErrorContains(t, err, "find the machine of the server")
}

func TestTheOwnerIsNotMadeWhenTheRepositoriesFail(t *testing.T) {
	for name, fail := range map[string]func(m *mocked){
		"the machine of the server": func(m *mocked) {
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{}, errFailure)
		},
		"the person": func(m *mocked) {
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{}, person.ErrMachineNotFound)
			m.persons.EXPECT().ByName(mock.Anything, "ada").Return(person.Person{}, errFailure)
		},
		"the machine": func(m *mocked) {
			m.machines.EXPECT().Own(mock.Anything).Return(person.Machine{}, person.ErrMachineNotFound)
			m.persons.EXPECT().ByName(mock.Anything, "ada").Return(person.Person{}, person.ErrPersonNotFound)
			m.persons.EXPECT().Add(mock.Anything, "ada", start).Return(person.Person{ID: 1, Name: "ada"}, nil)
			m.machines.EXPECT().Add(mock.Anything, int64(1), "server", []byte(nil), start).Return(person.Machine{}, errFailure)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMocked(t)
			fail(m)

			err := m.people.EnsureOwner(t.Context())

			require.ErrorIs(t, err, errFailure)
		})
	}
}
