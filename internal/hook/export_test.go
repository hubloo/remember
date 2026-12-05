package hook

import (
	"testing"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/config"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// PanicWiring makes the wiring of the hooks of the command panic until the test ends.
func PanicWiring(t testing.TB) {
	t.Helper()
	before := wireHooks
	wireHooks = func(config.Client, string, zerolog.Logger) (*Hooks, *versions, error) { panic("a bug") }
	t.Cleanup(func() { wireHooks = before })
}

// SetUserID makes the hooks run as the user id until the test ends.
func SetUserID(t testing.TB, id int) {
	t.Helper()
	before := userID
	userID = func() int { return id }
	t.Cleanup(func() { userID = before })
}

// TurnRecord returns the record of a queue that holds trace.
func TurnRecord(trace *rememberv1.TurnTrace) []byte {
	data, err := encode(turnRecord, trace)
	if err != nil {
		panic(err)
	}
	return data
}
