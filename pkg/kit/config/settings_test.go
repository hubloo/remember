package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/pkg/kit/config"
)

type tools struct {
	Sheds map[string]config.Typed `yaml:"sheds"`
}

type lawnmower struct {
	Blade  string `yaml:"blade"`
	Height int    `yaml:"height"`
}

func TestTypedKeepsTheSettingsOfItsType(t *testing.T) {
	got, err := config.Parse[tools]([]byte("sheds:\n  north:\n    type: lawnmower\n    blade: steel\n    height: 4\n  south: { type: rake }\n"))

	require.NoError(t, err)
	require.Len(t, got.Sheds, 2)
	assert.Equal(t, "lawnmower", got.Sheds["north"].Type)
	var mower lawnmower
	require.NoError(t, got.Sheds["north"].Settings.Decode(&mower))
	assert.Equal(t, lawnmower{Blade: "steel", Height: 4}, mower)
	assert.Equal(t, "rake", got.Sheds["south"].Type)
	require.NoError(t, got.Sheds["south"].Settings.Decode(&struct{}{}))
}

func TestTypedLeavesTheTypeEmptyWithoutOne(t *testing.T) {
	got, err := config.Parse[tools]([]byte("sheds:\n  north:\n    blade: steel\n  south:\n"))

	require.NoError(t, err)
	assert.Empty(t, got.Sheds["north"].Type)
	assert.Empty(t, got.Sheds["south"].Type)
	require.NoError(t, got.Sheds["south"].Settings.Decode(&lawnmower{}))
}

func TestTypedRefusesWhatIsNoMapping(t *testing.T) {
	_, err := config.Parse[tools]([]byte("sheds:\n  north: lawnmower\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, "INVALID_CONFIG_FILE: [2:10] settings are a mapping of keys and values, not a string", err.Error())
}

func TestTypedRefusesATypeThatIsNoText(t *testing.T) {
	_, err := config.Parse[tools]([]byte("sheds:\n  north:\n    type: [lawnmower]\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "[3:11]")
}

func TestSettingsRefuseAnUnknownKeyWithItsLineInTheFile(t *testing.T) {
	got, err := config.Parse[tools]([]byte("sheds:\n  north:\n    type: lawnmower\n    blade: steel\n    colour: green\n"))
	require.NoError(t, err)

	err = got.Sheds["north"].Settings.Decode(&lawnmower{})

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, `INVALID_CONFIG_FILE: [5:5] unknown field "colour"`, err.Error())
}

func TestSettingsOfAFileSayWhichFileTheyAreWrittenIn(t *testing.T) {
	path := writeFile(t, "sheds:\n  north:\n    type: lawnmower\n    colour: green\n")
	got, err := config.LoadFile[tools](path)
	require.NoError(t, err)

	err = got.Sheds["north"].Settings.Decode(&lawnmower{})

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, `INVALID_CONFIG_FILE: `+path+`: [4:5] unknown field "colour"`, err.Error())
}

func TestSettingsRefuseAValueOfTheWrongType(t *testing.T) {
	got, err := config.Parse[config.Settings]([]byte("height: tall\n"))
	require.NoError(t, err)

	err = got.Decode(&lawnmower{})

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "[1:9]")
}

func TestSettingsReadAWholeDocument(t *testing.T) {
	got, err := config.Parse[config.Settings]([]byte("blade: steel\n"))
	require.NoError(t, err)

	var mower lawnmower
	require.NoError(t, got.Decode(&mower))

	assert.Equal(t, "steel", mower.Blade)
}

func TestSettingsWithNothingInThemLeaveTheValue(t *testing.T) {
	mower := lawnmower{Blade: "steel"}

	require.NoError(t, config.Settings{}.Decode(&mower))

	assert.Equal(t, lawnmower{Blade: "steel"}, mower)
}

func TestSettingsReadIntoAMap(t *testing.T) {
	got, err := config.Parse[config.Settings]([]byte("blade: steel\nheight: 4\n"))
	require.NoError(t, err)

	var all map[string]any
	require.NoError(t, got.Decode(&all))

	assert.Equal(t, map[string]any{"blade": "steel", "height": uint64(4)}, all)
}
