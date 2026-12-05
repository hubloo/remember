package launchagent

import "time"

// NewLaunchctlWithin returns the Launchd NewLaunchctl returns, looking for a job that leaves the
// session every poll, for at most timeout.
func NewLaunchctlWithin(path string, uid int, poll, timeout time.Duration) Launchd {
	l, _ := NewLaunchctl(path, uid).(*launchctl)
	l.poll, l.timeout = poll, timeout
	return l
}

// Encode and Decode expose encode and decode to the tests.
var (
	Encode = encode
	Decode = decode
)
