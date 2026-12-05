package hook

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAgeReadsAsAPersonSaysIt(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		-time.Hour:         "less than a minute",
		30 * time.Second:   "less than a minute",
		12 * time.Minute:   "12 min",
		3 * time.Hour:      "3 h",
		47 * time.Hour:     "47 h",
		4 * 24 * time.Hour: "4 days",
	} {
		assert.Equal(t, want, age(d), d)
	}
}
