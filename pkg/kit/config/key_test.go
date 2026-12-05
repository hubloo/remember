package config_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/pkg/kit/config"
)

type named struct {
	Sheds map[config.Key]string `yaml:"sheds"`
}

func TestKeyKeepsWhereTheFileWritesIt(t *testing.T) {
	got, err := config.Parse[named]([]byte("sheds:\n  north: lawnmower\n  'south yard': rake\n  \"\": spade\n  7: hoe\n"))

	require.NoError(t, err)
	assert.Equal(t, map[config.Key]string{
		{Name: "north", Line: 2, Column: 3}:      "lawnmower",
		{Name: "south yard", Line: 3, Column: 3}: "rake",
		{Name: "", Line: 4, Column: 3}:           "spade",
		{Name: "7", Line: 5, Column: 3}:          "hoe",
	}, got.Sheds)
}

func TestKeyRefusesAKeyWrittenTwice(t *testing.T) {
	_, err := config.Parse[named]([]byte("sheds:\n  north: lawnmower\n  north: rake\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "[3:3]")
}

func TestKeyRefusesAKeyThatIsNoScalar(t *testing.T) {
	_, err := config.Parse[named]([]byte("sheds:\n  ? [north]\n  : lawnmower\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "[3:3]")
}

func TestKeyTakesTheNameOfAnAnchoredKey(t *testing.T) {
	got, err := config.Parse[named]([]byte("sheds:\n  &n north: lawnmower\n"))

	require.NoError(t, err)
	assert.Equal(t, map[config.Key]string{{Name: "north", Line: 2, Column: 6}: "lawnmower"}, got.Sheds)
}

func TestKeyPositionIsTheLineAndTheColumn(t *testing.T) {
	assert.Equal(t, "[2:3]", config.Key{Name: "north", Line: 2, Column: 3}.Position())
}

func TestKeysCompareByWhereTheyAreWritten(t *testing.T) {
	keys := []config.Key{{Name: "c", Line: 3, Column: 1}, {Name: "b", Line: 1, Column: 9}, {Name: "a", Line: 1, Column: 2}, {Name: "d"}, {Name: "e"}}

	slices.SortFunc(keys, config.Key.Compare)

	assert.Equal(t, []config.Key{{Name: "d"}, {Name: "e"}, {Name: "a", Line: 1, Column: 2}, {Name: "b", Line: 1, Column: 9}, {Name: "c", Line: 3, Column: 1}}, keys)
}
