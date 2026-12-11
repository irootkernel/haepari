//go:build darwin

package platform

import (
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// xucredVersion is <sys/ucred.h> XUCRED_VERSION; x/sys/unix v0.47.0 does not define it.
const xucredVersion = 0

var errPeerCredential = errors.New("peer credential unavailable")

// PeerCheck names the control-socket peer check this platform enforces.
func PeerCheck() string { return PeerCheckUID }

// PeerCredentialReader returns the accepted-connection UID reader, or nil where unsupported.
func PeerCredentialReader() func(net.Conn) (uint32, error) { return peerUID }

// peerUID reads LOCAL_PEERCRED from a connected Unix socket.
func peerUID(conn net.Conn) (uint32, error) {
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return 0, errPeerCredential
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Xucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return 0, err
	}
	return credentialUID(cred, credErr)
}

// credentialUID is the pure decision; GetsockoptXucred returns a non-nil struct even on error.
func credentialUID(cred *unix.Xucred, err error) (uint32, error) {
	if err != nil {
		return 0, err
	}
	if cred == nil || cred.Version != xucredVersion {
		return 0, errPeerCredential
	}
	return cred.Uid, nil
}
