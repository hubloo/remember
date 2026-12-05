package recap_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/records"
)

func TestBuildKeepsAPersonWithThousandsOfFactsWithinTheBudget(t *testing.T) {
	m := newMemory(t)
	thousands(m)

	got := build(t, m, golang)

	require.True(t, strings.HasPrefix(got, fixedBlock))
	assert.LessOrEqual(t, len(got)-len(fixedBlock), recap.Budget)
	assert.Greater(t, len(got)-len(fixedBlock), recap.Budget-200, "the budget used")
	assert.True(t, utf8.ValidString(got))
	for _, heading := range []string{"## The user\n", "## Organization\n", "## This project\n", "## Open threads\n"} {
		assert.Contains(t, got, "\n\n"+heading)
	}
	for _, l := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(got, fixedBlock), "\n"), "\n") {
		if strings.HasPrefix(l, "- ") {
			assert.Regexp(t, `  #\d+$`, l)
		}
	}
}

func BenchmarkBuildOfAPersonWithThousandsOfFacts(b *testing.B) {
	m := newMemory(b)
	thousands(m)
	builder := m.builder(now)

	for b.Loop() {
		if _, err := builder.Build(b.Context(), person, golang); err != nil {
			b.Fatal(err)
		}
	}
}

// thousands fills m with a person who holds thousands of facts and a hundred open threads, in the
// order their repositories give them.
func thousands(m *memory) {
	m.machines[person] = map[int64]string{laptop: "laptop", studio: "studio"}
	id := int64(0)
	add := func(place records.Place, count int) {
		for i := range count {
			id++
			nature := records.Natures()[i*len(records.Natures())/count]
			statement := strings.Repeat("A fact of the "+string(place.Level)+" level worth knowing, ", 1+i%3) + "and why."
			m.addFacts(person, fact(id, place, nature, now.Add(-time.Duration(i)*time.Minute), statement))
		}
	}
	add(ofUser, 2000)
	add(ofGolang, 1000)
	add(ofGo, 5000)
	for i := range 100 {
		id++
		m.addThreads(person, thread(id, golang, laptop+int64(i%2), now.Add(-time.Duration(i)*time.Hour),
			"Thread "+strings.Repeat("x", i%40), "what is left to do on it, and where it stands."))
	}
}
