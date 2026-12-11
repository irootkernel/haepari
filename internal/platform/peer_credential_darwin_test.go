//go:build darwin

package platform

import (
	"errors"
	"net"
	"os"
	"path/filepath"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"golang.org/x/sys/unix"
)

var _ = ginkgo.Describe("Task050PeerCredential", ginkgo.Label("unit"), func() {
	ginkgo.It("reads the same-user credential on both sides of a real Unix socket", func() {
		dir, err := os.MkdirTemp("/tmp", "hp-peer-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		ginkgo.DeferCleanup(os.RemoveAll, dir)
		listener, err := net.Listen("unix", filepath.Join(dir, "s"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer listener.Close()
		accepted := make(chan net.Conn, 1)
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				accepted <- conn
			}
			close(accepted)
		}()
		dialed, err := net.Dial("unix", filepath.Join(dir, "s"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer dialed.Close()
		server := <-accepted
		gomega.Expect(server).NotTo(gomega.BeNil())
		defer server.Close()
		for _, conn := range []net.Conn{server, dialed} {
			uid, err := peerUID(conn)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(uid).To(gomega.Equal(uint32(os.Getuid())))
		}
		left, right := net.Pipe()
		defer left.Close()
		defer right.Close()
		_, err = peerUID(left)
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Expect(PeerCheck()).To(gomega.Equal(PeerCheckUID))
		gomega.Expect(PeerCredentialReader()).NotTo(gomega.BeNil())
	})

	ginkgo.It("accepts only a version-0 credential without an error", func() {
		failure := errors.New("getsockopt failed")
		_, err := credentialUID(&unix.Xucred{Version: 0, Uid: 7}, failure)
		gomega.Expect(err).To(gomega.MatchError(failure))
		_, err = credentialUID(nil, nil)
		gomega.Expect(err).To(gomega.MatchError(errPeerCredential))
		_, err = credentialUID(&unix.Xucred{Version: 1, Uid: 7}, nil)
		gomega.Expect(err).To(gomega.MatchError(errPeerCredential))
		uid, err := credentialUID(&unix.Xucred{Version: 0, Uid: 7}, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(uid).To(gomega.Equal(uint32(7)))
	})
})
