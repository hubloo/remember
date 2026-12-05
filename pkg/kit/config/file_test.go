package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/pkg/kit/config"
)

type garden struct {
	Name  string `yaml:"name"`
	Beds  int    `yaml:"beds"`
	Water struct {
		Every string `yaml:"every"`
	} `yaml:"water"`
	Plants []string `yaml:"plants"`
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoadFileReadsTheFile(t *testing.T) {
	path := writeFile(t, "name: kitchen\nbeds: 3\nwater:\n  every: morning\nplants: [basil, mint]\n")

	got, err := config.LoadFile[garden](path)

	require.NoError(t, err)
	assert.Equal(t, "kitchen", got.Name)
	assert.Equal(t, 3, got.Beds)
	assert.Equal(t, "morning", got.Water.Every)
	assert.Equal(t, []string{"basil", "mint"}, got.Plants)
}

func TestLoadFileGivesTheZeroValueWithoutAFile(t *testing.T) {
	got, err := config.LoadFile[garden](filepath.Join(t.TempDir(), "config.yaml"))

	require.NoError(t, err)
	assert.Equal(t, garden{}, got)
}

func TestLoadFileGivesTheZeroValueForAFileWithNothingInIt(t *testing.T) {
	for _, content := range []string{"", "\n", "# nothing yet\n", "---\n", "~\n", "{}\n"} {
		got, err := config.LoadFile[garden](writeFile(t, content))

		require.NoError(t, err, content)
		assert.Equal(t, garden{}, got, content)
	}
}

func TestLoadFileRefusesAnUnknownKeyWithItsLine(t *testing.T) {
	path := writeFile(t, "name: kitchen\nwater:\n  every: morning\n  colour: blue\n")

	_, err := config.LoadFile[garden](path)

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, `INVALID_CONFIG_FILE: `+path+`: [4:3] unknown field "colour"`, err.Error())
}

func TestLoadFileRefusesWhatIsNotItsYAML(t *testing.T) {
	for content, where := range map[string]string{
		"beds: three\n":                    "[1:7]",
		"name: [kitchen\n":                 "[1:7]",
		"name: kitchen\nname: garden\n":    "[2:1]",
		"- kitchen\n":                      "[1:1]",
		"name: kitchen\n---\nname: roof\n": "[2:1]",
		"name: !!str kitchen\n":            "[1:7]",
		"base: &b kitchen\nname: *b\n":     "[2:7]",
	} {
		_, err := config.LoadFile[garden](writeFile(t, content))

		require.ErrorIs(t, err, config.ErrInvalidFile, content)
		assert.Contains(t, err.Error(), where, content)
	}
}

func TestLoadFileNeverQuotesTheFile(t *testing.T) {
	_, err := config.LoadFile[garden](writeFile(t, "name: kitchen\nsecret: do-not-print\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.NotContains(t, err.Error(), "do-not-print")
}

func TestLoadFileFailsOnAFileItCannotRead(t *testing.T) {
	_, err := config.LoadFile[garden](t.TempDir())

	require.ErrorContains(t, err, "read the configuration file")
	require.NotErrorIs(t, err, config.ErrInvalidFile)
}

func TestParseReadsYAML(t *testing.T) {
	got, err := config.Parse[garden]([]byte("name: roof\n"))

	require.NoError(t, err)
	assert.Equal(t, "roof", got.Name)
}

func TestParseRefusesAnUnknownKeyWithItsLine(t *testing.T) {
	_, err := config.Parse[garden]([]byte("name: roof\nroof: flat\n"))

	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Equal(t, `INVALID_CONFIG_FILE: [2:1] unknown field "roof"`, err.Error())
}
