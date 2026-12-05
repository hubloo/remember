package mcp

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/project"
)

var written = time.Date(2026, 11, 30, 9, 41, 0, 0, time.UTC)

func TestAPlaceReadsAsTheLineShowsIt(t *testing.T) {
	assert.Equal(t, "remember", Place{Level: LevelProject, Name: "remember"}.String())
	assert.Equal(t, "org acme", Place{Level: LevelOrganization, Name: "acme"}.String())
	assert.Equal(t, "org", Place{Level: LevelOrganization}.String(), "an organization the memory did not name")
	assert.Equal(t, "user", Place{Level: LevelUser, Name: "ignored"}.String())
	assert.Equal(t, "remember", Place{Level: Level(9), Name: "remember"}.String(), "a level of a newer memory")
}

func TestTheHeadLeavesOutWhatTheMemoryDidNotSay(t *testing.T) {
	full := Item{ID: 1204, Kind: "fact", Place: Place{Name: "remember"}, Date: written}

	assert.Equal(t, "#1204 (fact · remember · 2026-11-30)", head(full))
	assert.Equal(t, "#1204 (fact · remember · 2026-11-30 · replaced by #1300)", head(full, "replaced by #1300"))
	assert.Equal(t, "#7 (entry)", head(Item{ID: 7, Kind: "entry"}))
	assert.Equal(t, "#7", head(Item{ID: 7}))
}

func TestTheDateIsTheDayOfItsLocation(t *testing.T) {
	late := time.Date(2026, 11, 30, 23, 30, 0, 0, time.FixedZone("west", -5*3600))

	assert.Equal(t, "#1 (2026-11-30)", head(Item{ID: 1, Date: late}))
}

func TestHitLinesAreOneLineEach(t *testing.T) {
	hits := []Hit{
		{Item: Item{ID: 1204, Kind: "fact", Place: Place{Level: LevelUser}, Date: written}, Line: "Prefers tabs\nover spaces "},
		{Item: Item{ID: 88123, Kind: "entry", Place: Place{Name: "remember"}, Date: written}, Line: ""},
	}

	assert.Equal(t, "#1204 (fact · user · 2026-11-30) Prefers tabs over spaces\n#88123 (entry · remember · 2026-11-30)", hitLines(hits))
}

func TestHitLinesStopAtTheLimit(t *testing.T) {
	hits := make([]Hit, 0, searchLimit+3)
	for i := range searchLimit + 3 {
		hits = append(hits, Hit{Item: Item{ID: ID(i + 1)}, Line: "line " + strconv.Itoa(i+1)})
	}

	lines := strings.Split(hitLines(hits), "\n")

	assert.Len(t, lines, searchLimit)
	assert.Equal(t, "#10 line 10", lines[searchLimit-1])
}

func TestAHitLineIsCutAtTheLimit(t *testing.T) {
	long := strings.Repeat("é", lineLimit-10) + " " + strings.Repeat("日本", 20)
	hits := []Hit{{Item: Item{ID: 1}, Line: long}, {Item: Item{ID: 2}, Line: strings.Repeat("ü", lineLimit)}}

	lines := strings.Split(hitLines(hits), "\n")

	cut := strings.TrimPrefix(lines[0], "#1 ")
	assert.Equal(t, lineLimit, utf8.RuneCountInString(cut))
	assert.True(t, utf8.ValidString(cut), "cut between two runes")
	assert.True(t, strings.HasSuffix(cut, "本…"), cut)
	assert.Equal(t, "#2 "+strings.Repeat("ü", lineLimit), lines[1], "a line at the limit is whole")
	assert.Equal(t, "ab…", clip("ab c", 3), "no space before the cut")
}

func TestNothingFoundSaysWhereItLooked(t *testing.T) {
	here := project.Project{Key: "github.com/hubloo/remember", Organization: "github.com/hubloo", Name: "remember"}

	assert.Equal(t, `nothing found in this project; try other words, or project "all"`, nothingFound(Query{Project: here}))
	assert.Equal(t, `nothing found; try other words, or project "all"`, nothingFound(Query{}), "a session in no project")
	assert.Equal(t, "nothing found in any project; try other words", nothingFound(Query{Project: here, In: AllProjects}))
	assert.Equal(t, `nothing found in colony; try other words, or project "all"`, nothingFound(Query{Project: here, In: "colony"}))
}

func TestAnUnknownProjectGetsTheKnownOnes(t *testing.T) {
	assert.Equal(t, `no project named "colonie"; the projects the memory knows: colony, remember`,
		knownProjects("colonie", []string{"colony", "remember"}))
	assert.Equal(t, `no project named "colony"; the memory knows no project yet`, knownProjects("colony", nil))
	assert.Equal(t, `no project named "colony"`, unknownProject("colony"), "when the memory cannot list them")
}

func TestTheKnownProjectsAreCapped(t *testing.T) {
	known := make([]string, 0, knownLimit+5)
	for i := range knownLimit + 5 {
		known = append(known, "p"+strconv.Itoa(i))
	}

	answer := knownProjects("x", known)

	assert.True(t, strings.HasSuffix(answer, ", p19, and 5 more"), answer)
	assert.NotContains(t, answer, "p20")
}

func TestEntriesFollowTheOrderAsked(t *testing.T) {
	found := []Entry{
		{Item: Item{ID: 88123, Kind: "entry", Place: Place{Name: "remember"}, Date: written}, Text: "Moved the queue\n\nto one file per session."},
		{
			Item: Item{ID: 1204, Kind: "fact", Place: Place{Name: "remember"}, Date: written},
			Text: "Run the tests through colony.", Why: "The guard refuses go test.", ReplacedBy: 1300,
		},
	}

	want := "#1204 (fact · remember · 2026-11-30 · replaced by #1300)\n" +
		"Run the tests through colony.\n" +
		"Why: The guard refuses go test.\n" +
		"---\n" +
		"#5 not found\n" +
		"---\n" +
		"#88123 (entry · remember · 2026-11-30)\n" +
		"Moved the queue\n\nto one file per session."
	assert.Equal(t, want, entries([]ID{1204, 5, 88123}, found))
}

func TestAnEntryWithoutTextIsItsHead(t *testing.T) {
	assert.Equal(t, "#3 (thread)", entries([]ID{3}, []Entry{{Item: Item{ID: 3, Kind: "thread"}, Text: " \n"}}))
}

func TestRememberedSaysWhatTheMemoryDid(t *testing.T) {
	assert.Equal(t, "new #95001", remembered(Remembered{ID: 95001}))
	assert.Equal(t, "already known as #1204", remembered(Remembered{ID: 1204, Known: true}))
	assert.Equal(t, "new #95002, replaces #12", remembered(Remembered{ID: 95002, Replaced: 12}))
	assert.Equal(t, "already known as #1204, replaces #12", remembered(Remembered{ID: 1204, Known: true, Replaced: 12}))
	assert.Equal(t, "forgotten #12", forgotten(12))
}
