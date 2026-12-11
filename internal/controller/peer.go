package controller

import "net"

// peerListener refuses control-socket peers whose UID differs from the
// controller's own.
type peerListener struct {
	net.Listener
	uid  uint32
	read func(net.Conn) (uint32, error)
}

func newPeerListener(l net.Listener, uid uint32, read func(net.Conn) (uint32, error)) net.Listener {
	return &peerListener{Listener: l, uid: uid, read: read}
}

// servingListener installs the peer check where the platform supplies a reader.
// A nil reader (unsupported platform) serves the listener unwrapped.
func servingListener(l net.Listener, uid uint32, read func(net.Conn) (uint32, error)) net.Listener {
	if read == nil {
		return l
	}
	return newPeerListener(l, uid, read)
}

// Accept closes a different-UID or unreadable peer before any byte is read and
// continues; it returns only the underlying listener's errors, unchanged. It
// writes no envelope and no log.
func (l *peerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if uid, err := l.read(conn); err == nil && uid == l.uid {
			return conn, nil
		}
		_ = conn.Close()
	}
}
