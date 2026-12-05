package patterns_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/capture/patterns"
)

// quick is a text made for a rule to read it again from each of its candidates: a rule that did
// would take seconds for a few tens of kilobytes, and minutes for a megabyte.
type quick struct {
	name string
	text string
}

// repeated returns unit repeated over quickSize bytes.
func repeated(unit string) string {
	return strings.Repeat(unit, quickSize/len(unit))
}

// runQuick asserts that the filter redacts each text within quickBound: every rule reads a text in
// a time its length bounds.
func runQuick(t *testing.T, cases []quick) {
	t.Helper()
	filter := patterns.New()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			began := time.Now()
			filter.Redact(c.text)

			assert.Less(t, time.Since(began), quickBound)
		})
	}
}
