package unixsocket

import (
	"errors"
	"fmt"
	"net"
)

var errNotUnix = errors.New("not a unix socket connection")

// peerUID returns the user id of the process at the other end of a Unix socket connection.
func peerUID(conn net.Conn) (int, error) {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, errNotUnix
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return 0, fmt.Errorf("reach the socket of the connection: %w", err)
	}
	var uid int
	var credErr error
	if err := raw.Control(func(fd uintptr) { uid, credErr = fdPeerUID(int(fd)) }); err != nil {
		return 0, fmt.Errorf("reach the socket of the connection: %w", err)
	}
	if credErr != nil {
		return 0, fmt.Errorf("read the credentials of the peer: %w", credErr)
	}
	return uid, nil
}
