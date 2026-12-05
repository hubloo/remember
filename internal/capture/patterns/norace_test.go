//go:build !race

package patterns_test

import "time"

// A megabyte of any text takes the filter a fraction of a second.
const (
	quickSize  = 1 << 20
	quickBound = time.Second
)
