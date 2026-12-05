package transport

import "time"

// SetIdleTimeout sets the idle timeout of the servers Serve starts until the test ends, and
// returns the function that sets it back.
func SetIdleTimeout(d time.Duration) func() {
	before := idleTimeout
	idleTimeout = d
	return func() { idleTimeout = before }
}

// SetWriteTimeout sets the time a request has to be answered until the test ends, and returns the
// function that sets it back.
func SetWriteTimeout(d time.Duration) func() {
	before := writeTimeout
	writeTimeout = d
	return func() { writeTimeout = before }
}

// SetReadTimeout sets the read timeout of the servers Serve starts until the test ends, and
// returns the function that sets it back.
func SetReadTimeout(d time.Duration) func() {
	before := readTimeout
	readTimeout = d
	return func() { readTimeout = before }
}

// SetShutdownTimeout sets how long the stop of a listener waits for its requests until the test
// ends, and returns the function that sets it back.
func SetShutdownTimeout(d time.Duration) func() {
	before := shutdownTimeout
	shutdownTimeout = d
	return func() { shutdownTimeout = before }
}
