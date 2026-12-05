package convert_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// enum is a value of an enum of the schema.
type enum interface {
	comparable
	Number() protoreflect.EnumNumber
	Descriptor() protoreflect.EnumDescriptor
}

// checkValues checks that v pairs every value of domain with a value of the schema other than
// UNSPECIFIED, and every value of the schema but UNSPECIFIED with one of domain, both ways; of
// returns the value of the schema of a number.
func checkValues[D ~string, S enum](t *testing.T, v convert.Values[D, S], domain []D, of func(protoreflect.EnumNumber) S) {
	t.Helper()
	for _, d := range domain {
		wire := v.Wire(d)
		assert.NotZero(t, wire.Number(), "%s has its value in the schema", d)
		back, ok := v.Domain(wire)
		assert.True(t, ok, d)
		assert.Equal(t, d, back, "%s goes back to itself", d)
	}
	values := of(0).Descriptor().Values()
	for i := range values.Len() {
		n := values.Get(i).Number()
		d, ok := v.Domain(of(n))
		if n == 0 {
			assert.False(t, ok, "UNSPECIFIED stands for nothing")
			continue
		}
		assert.True(t, ok, "%s stands for a value of the domain", values.Get(i).Name())
		assert.Contains(t, domain, d)
	}
}

func TestKindsPairEveryKind(t *testing.T) {
	kinds := []store.Kind{store.KindJournalEntry, store.KindSessionSummary, store.KindThread, store.KindFact}
	checkValues(t, convert.Kinds, kinds, func(n protoreflect.EnumNumber) rememberv1.Kind { return rememberv1.Kind(n) })
}

func TestLevelsPairEveryLevel(t *testing.T) {
	checkValues(t, convert.Levels, records.Levels(), func(n protoreflect.EnumNumber) rememberv1.Level { return rememberv1.Level(n) })
}

func TestStatesPairEveryState(t *testing.T) {
	checkValues(t, convert.States, records.States(), func(n protoreflect.EnumNumber) rememberv1.FactState { return rememberv1.FactState(n) })
}

func TestGenresPairEveryGenre(t *testing.T) {
	checkValues(t, convert.Genres, records.Genres(), func(n protoreflect.EnumNumber) rememberv1.JournalGenre { return rememberv1.JournalGenre(n) })
}

func TestNaturesPairEveryNature(t *testing.T) {
	checkValues(t, convert.Natures, records.Natures(), func(n protoreflect.EnumNumber) rememberv1.FactNature { return rememberv1.FactNature(n) })
}

func TestOriginsPairEveryOrigin(t *testing.T) {
	checkValues(t, convert.Origins, records.Origins(), func(n protoreflect.EnumNumber) rememberv1.FactOrigin { return rememberv1.FactOrigin(n) })
}

func TestWireIsUnspecifiedForAValueTheSchemaHasNot(t *testing.T) {
	assert.Equal(t, rememberv1.Kind_KIND_UNSPECIFIED, convert.Kinds.Wire("raw_trace"))
}

func TestDomainKnowsNoValueOfANewerSchema(t *testing.T) {
	_, ok := convert.Levels.Domain(rememberv1.Level(99))
	assert.False(t, ok)
}
