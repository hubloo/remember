package secret_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
)

func TestCheckProviderTakesTheNamesOfTheConfiguration(t *testing.T) {
	for _, name := range []string{"claude", "local", "openai-2", "my_provider", "9", strings.Repeat("a", 64)} {
		assert.NoError(t, secret.CheckProvider(name), name)
	}
}

func TestCheckProviderRefusesWhatCannotNameAFile(t *testing.T) {
	for _, name := range []string{
		"", ".", "..", "../claude", "a/b", ".hidden", "-flag", "_under", "Claude", "with space",
		"claude\x00", "clé", strings.Repeat("a", 65),
	} {
		require.ErrorIs(t, secret.CheckProvider(name), secret.ErrInvalidProvider, "%q", name)
	}
}

func TestCheckProviderLeavesTheNameOutOfItsError(t *testing.T) {
	err := secret.CheckProvider("sk-Example-Key")

	require.ErrorIs(t, err, secret.ErrInvalidProvider)
	assert.NotContains(t, err.Error(), "sk-Example-Key")
}

func TestCheckKeyTakesTheKeysOfTheProviders(t *testing.T) {
	for _, key := range []string{"sk-example-0123456789", "k", strings.Repeat("x", secret.MaxKeySize), "clé"} {
		assert.NoError(t, secret.CheckKey(key), key)
	}
}

func TestCheckKeyRefusesAnEmptyKey(t *testing.T) {
	for _, key := range []string{"", " ", "\n", "\t \r\n"} {
		require.ErrorIs(t, secret.CheckKey(key), secret.ErrEmptyKey, "%q", key)
	}
}

func TestCheckKeyRefusesWhatIsNoKey(t *testing.T) {
	for name, key := range map[string]string{
		"too long":          strings.Repeat("x", secret.MaxKeySize+1),
		"not UTF-8":         "sk-\xff",
		"a space inside":    "sk example",
		"a space around":    " sk-example",
		"a newline inside":  "sk-\nexample",
		"a newline after":   "sk-example\n",
		"a null byte":       "sk-\x00example",
		"a control":         "sk-\x1bexample",
		"a no-break space":  "sk- example",
		"a delete":          "sk-\x7fexample",
		"a line separator":  "sk- example",
		"a carriage return": "sk-example\r",
	} {
		require.ErrorIs(t, secret.CheckKey(key), secret.ErrInvalidKey, name)
	}
}

func TestCheckKeyLeavesTheKeyOutOfItsError(t *testing.T) {
	err := secret.CheckKey("sk-example key")

	require.ErrorIs(t, err, secret.ErrInvalidKey)
	assert.NotContains(t, err.Error(), "sk-example")
}
