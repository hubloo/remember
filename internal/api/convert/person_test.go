package convert_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/transport"
)

func TestPersonCarriesAPerson(t *testing.T) {
	got := convert.Person(person.Person{ID: 3, Name: "ada", CreatedAt: time.Now()})

	assert.Equal(t, uint64(3), got.GetId())
	assert.Equal(t, "ada", got.GetName())
}

func TestMachineCarriesAMachineAndTheKeyIdOfItsKey(t *testing.T) {
	joined := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	key := []byte("the public key of the laptop")

	got := convert.Machine(person.Machine{ID: 7, PersonID: 3, Name: "laptop", PublicKey: key, JoinedAt: joined})

	assert.Equal(t, uint64(7), got.GetId())
	assert.Equal(t, "laptop", got.GetName())
	assert.Equal(t, transport.FingerprintOf(key).String(), got.GetKeyId())
	assert.True(t, joined.Equal(got.GetJoinedAt().AsTime()))
	assert.Nil(t, got.GetLastSeenAt())
}

func TestMachineCarriesNoKeyIdForTheMachineOfTheServer(t *testing.T) {
	got := convert.Machine(person.Machine{ID: 1, PersonID: 1, Name: "server", JoinedAt: time.Now()})

	assert.Empty(t, got.GetKeyId())
}
