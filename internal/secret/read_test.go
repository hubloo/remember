package secret_test

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/secret"
)

func TestReadKeyReadsTheKeyOfItsInput(t *testing.T) {
	key, err := secret.ReadKey(strings.NewReader("sk-example-0123456789"))

	require.NoError(t, err)
	assert.Equal(t, "sk-example-0123456789", key)
}

func TestReadKeyTrimsWhatSurroundsTheKey(t *testing.T) {
	for _, input := range []string{"sk-example\n", "sk-example\r\n", "  sk-example \t\n\n", "\nsk-example"} {
		key, err := secret.ReadKey(strings.NewReader(input))

		require.NoError(t, err, "%q", input)
		assert.Equal(t, "sk-example", key, "%q", input)
	}
}

func TestReadKeyTakesTheLongestKeyFollowedByItsNewline(t *testing.T) {
	long := strings.Repeat("x", secret.MaxKeySize)

	key, err := secret.ReadKey(strings.NewReader(long + "\n"))

	require.NoError(t, err)
	assert.Equal(t, long, key)
}

func TestReadKeyRefusesAnEmptyInput(t *testing.T) {
	for _, input := range []string{"", "\n", "   \n"} {
		_, err := secret.ReadKey(strings.NewReader(input))

		require.ErrorIs(t, err, secret.ErrEmptyKey, "%q", input)
	}
}

func TestReadKeyRefusesAnInputOfTwoLines(t *testing.T) {
	_, err := secret.ReadKey(strings.NewReader("sk-example\nsk-other\n"))

	require.ErrorIs(t, err, secret.ErrInvalidKey)
}

func TestReadKeyRefusesAKeyTooLong(t *testing.T) {
	_, err := secret.ReadKey(strings.NewReader(strings.Repeat("x", secret.MaxKeySize+1)))

	require.ErrorIs(t, err, secret.ErrInvalidKey)
}

func TestReadKeyStopsReadingAnEndlessInput(t *testing.T) {
	_, err := secret.ReadKey(endless{})

	require.ErrorIs(t, err, secret.ErrInvalidKey)
}

// endless is an input that never ends.
type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestReadKeyFailsWhenItsInputFails(t *testing.T) {
	broken := errors.New("broken input")

	_, err := secret.ReadKey(iotest.ErrReader(broken))

	require.ErrorIs(t, err, broken)
}
