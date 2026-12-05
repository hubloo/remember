package client

import "testing"

// SetUserID makes the client take uid for the user it runs as, until the test ends.
func SetUserID(t testing.TB, uid int) {
	t.Helper()
	before := userID
	userID = func() int { return uid }
	t.Cleanup(func() { userID = before })
}
