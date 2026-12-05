package unixsocket

import "net"

// WithPeer returns ln, a listener of Listen, handing out only the connections of the user uid,
// whose peer it reads with peer.
func WithPeer(ln net.Listener, uid int, peer func(net.Conn) (int, error)) net.Listener {
	l := ln.(*listener) //nolint:forcetypeassert // the tests pass a listener of Listen
	l.uid = uid
	l.peer = peer
	return l
}

// PeerUID is peerUID, for the tests.
var PeerUID = peerUID
