package client

import (
	"testing"
	"time"
)

// SetUserID makes the client take uid for the user it runs as, until the test ends.
func SetUserID(t testing.TB, uid int) {
	t.Helper()
	before := userID
	userID = func() int { return uid }
	t.Cleanup(func() { userID = before })
}

// SetDialTimeout bounds the dials of the clients made until the test ends at d.
func SetDialTimeout(t testing.TB, d time.Duration) {
	t.Helper()
	before := dialTimeout
	dialTimeout = d
	t.Cleanup(func() { dialTimeout = before })
}
