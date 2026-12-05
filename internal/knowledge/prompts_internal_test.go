package knowledge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnIDAnsweredReadsBackWithOrWithoutItsHash(t *testing.T) {
	for _, s := range []string{"1204", "#1204", " #1204\n"} {
		id, ok := parseID(s)
		assert.True(t, ok, s)
		assert.Equal(t, int64(1204), id, s)
	}
	for _, s := range []string{"", "0", "-3", "#", "the first", "12.5"} {
		_, ok := parseID(s)
		assert.False(t, ok, s)
	}
}
