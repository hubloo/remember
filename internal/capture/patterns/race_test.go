//go:build race

package patterns_test

import "time"

// The race detector slows the filter some twenty times: the texts of runQuick are shorter, which a
// rule that reads a text again from each candidate still takes seconds over.
const (
	quickSize  = 32 << 10
	quickBound = 2 * time.Second
)
