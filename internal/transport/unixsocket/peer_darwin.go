package unixsocket

import "golang.org/x/sys/unix"

func fdPeerUID(fd int) (int, error) {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, err //nolint:wrapcheck // peerUID wraps it
	}
	return int(cred.Uid), nil
}
