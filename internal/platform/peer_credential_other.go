//go:build !darwin

package platform

import "net"

// PeerCheck reports that only the socket and root file modes protect the
// control socket on this platform.
func PeerCheck() string { return PeerCheckPathPermissions }

// PeerCredentialReader returns nil: this platform has no peer check.
func PeerCredentialReader() func(net.Conn) (uint32, error) { return nil }
