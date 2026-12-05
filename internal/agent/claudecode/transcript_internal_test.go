package claudecode

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestATurnKeepsATextUpToItsBound(t *testing.T) {
	var b building

	kept := b.keep(strings.Repeat("seeds ", maxText/6+10))

	assert.LessOrEqual(t, len(kept), maxText)
	assert.Greater(t, len(kept), maxText-cutReach)
	assert.True(t, strings.HasSuffix(kept, " seeds"))
	assert.Equal(t, len(kept), b.kept)
}

func TestATurnKeepsNoMoreThanItsBoundInAll(t *testing.T) {
	b := building{kept: maxKept - 11}

	first := b.keep("seeds and soil")
	second := b.keep("water")

	assert.Equal(t, "seeds and", first)
	assert.Empty(t, second)
}

func TestAnEarlyOutputOfATurnOfHeavyTrafficKeepsNoPartOfAToken(t *testing.T) {
	token := "ghp_" + strings.Repeat("a1B2c3D4e5", 4)[:36]
	b := building{kept: maxKept - len("created ") - 20}

	kept := b.keep("created " + token + " for the deploy")

	assert.Equal(t, "created", kept)
}

func TestATextIsCutAtTheEndOfALineElseAtABlank(t *testing.T) {
	assert.Equal(t, "beds", cut("beds", 10))
	assert.Empty(t, cut("plant", 4), "a run without a blank is dropped whole")
	assert.Equal(t, "the beds", cut("the beds of the garden", 10))
	assert.Equal(t, "the beds", cut("the beds of the garden", 8), "a cut on a blank")
	assert.Equal(t, "é", cut("é é", 3), "the second é would be cut in its middle")
	assert.Equal(t, "the beds", cut("the beds\nof the garden", 15), "the end of a line wins over a blank")
	long := strings.Repeat("word ", cutReach/5+10)
	assert.Equal(t, "line\n"+long[:len(long)-1], cut("line\n"+long+"tail", len("line\n"+long)+2), "a line ended too far back")
}

func TestATextIsCutBeforeAKeyItsCutWouldLeaveOpen(t *testing.T) {
	opened := "the key:\n-----BEGIN " + "EC PRIVATE KEY-----\n" + strings.Repeat(strings.Repeat("S2V5TGluZQ", 6)+"\n", 10)
	closed := opened + "-----END " + "EC PRIVATE KEY-----\n"

	assert.Equal(t, "the key:\n", cut(closed+"and the rest", len(opened)))
	assert.Equal(t, strings.TrimSuffix(closed, "\n"), cut(closed+"and the rest", len(closed)+7), "a key the cut leaves whole")
}

func TestOnlyAnObjectHasMembers(t *testing.T) {
	for _, data := range []string{``, `[]`, `{`, `{"a"}`, `{"a":}`, `{"a":1 "b":2}`, `{"a":"open`, `{"a":{"b":1}`, `{1:2}`} {
		assert.False(t, members([]byte(data), func(_, _ []byte) {}), data)
	}
	var keys []string
	assert.True(t, members([]byte(` { "a" : [1, {"b": "}"}] , "c":true,"d":"say \"hi\"\\" } `), func(key, _ []byte) {
		keys = append(keys, string(key))
	}))
	assert.Equal(t, []string{"a", "c", "d"}, keys)
	assert.True(t, members([]byte(`{}`), func(_, _ []byte) { t.Fail() }))
}

func TestAValueThatIsNotAStringReadsEmpty(t *testing.T) {
	assert.Empty(t, stringOf([]byte(`7`)))
	assert.Empty(t, stringOf([]byte(`"bad \x"`)))
	assert.Equal(t, `say "hi"`, stringOf([]byte(`"say \"hi\""`)))
}
