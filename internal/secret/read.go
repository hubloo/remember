package secret

import (
	"fmt"
	"io"
	"strings"
)

// maxInput is the most ReadKey reads: a key of MaxKeySize and room for what surrounds it.
const maxInput = 2 * MaxKeySize

// ReadKey reads the key of a provider from r, as `remember provider key` reads its input rather
// than an argument, which the history of a shell keeps: the white space around it trimmed, the
// key checked by CheckKey.
func ReadKey(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	defer clear(data)
	if err != nil {
		return "", fmt.Errorf("read the key: %w", err)
	}
	if len(data) > maxInput {
		return "", fmt.Errorf("an input past %d bytes, longer than any key: %w", maxInput, ErrInvalidKey)
	}
	key := strings.TrimSpace(string(data))
	if err := CheckKey(key); err != nil {
		return "", err
	}
	return key, nil
}
