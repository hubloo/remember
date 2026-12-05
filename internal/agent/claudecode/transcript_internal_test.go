package claudecode

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestATurnKeepsATextUpToItsBound(t *testing.T) {
	var b building

	kept := b.keep(strings.Repeat("a", maxText+10))

	assert.Len(t, kept, maxText)
	assert.Equal(t, maxText, b.kept)
}

func TestATurnKeepsNoMoreThanItsBoundInAll(t *testing.T) {
	b := building{kept: maxKept - 4}

	first := b.keep("seeds and soil")
	second := b.keep("water")

	assert.Equal(t, "seed", first)
	assert.Empty(t, second)
}

func TestATextIsCutBetweenItsCharacters(t *testing.T) {
	assert.Equal(t, "plan", cut("plant", 4))
	assert.Equal(t, "é", cut("éé", 3), "the second é would be cut in its middle")
	assert.Equal(t, "beds", cut("beds", 10))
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
