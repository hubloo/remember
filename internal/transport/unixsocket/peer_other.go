//go:build !darwin && !linux

package unixsocket

import "errors"

var errNoPeerCredentials = errors.New("the credentials of a peer cannot be read on this system")

// fdPeerUID fails where the server cannot read the credentials of a peer, so the listener refuses
// every connection rather than trusting the mode of the socket alone.
func fdPeerUID(int) (int, error) {
	return 0, errNoPeerCredentials
}
