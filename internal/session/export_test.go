package session

import "time"

// FirstSentence exposes to the tests the first sentence of a text, which names a summary and a
// restored thread.
var FirstSentence = firstSentence

// NewEnderAt returns the Ender of p whose clock is now.
func NewEnderAt(p EnderParams, now func() time.Time) Ender {
	return newEnder(p, now)
}
