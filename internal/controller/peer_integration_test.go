//go:build integration

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/irootkernel/haepari/internal/platform"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// unixHTTPClient sends each request on a new connection to socket.
func unixHTTPClient(socket string) *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", socket)
	}}}
}

type profileReply struct {
	status int
	raw    []byte
	header http.Header
}

// profileGet sends one GET to http://localhost with the three protocol
// headers; extra headers are added, so a repeated name is sent twice.
func profileGet(c *http.Client, path string, headers ...string) profileReply {
	ginkgo.GinkgoHelper()
	request, err := http.NewRequest("GET", "http://localhost"+path, nil)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	request.Header.Set("X-Haepari-Protocol", protocol)
	request.Header.Set("X-Haepari-Protocol-Min", "1")
	request.Header.Set("X-Haepari-Protocol-Max", "1")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Add(headers[i], headers[i+1])
	}
	response, err := c.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return profileReply{status: response.StatusCode, raw: raw, header: response.Header}
}

// scriptedReader returns the scripted results in order, then the real reader.
type scriptedReader struct {
	mu     sync.Mutex
	script []func(net.Conn) (uint32, error)
	calls  int
}

func (r *scriptedReader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func (r *scriptedReader) read(conn net.Conn) (uint32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if len(r.script) == 0 {
		return platform.PeerCredentialReader()(conn)
	}
	next := r.script[0]
	r.script = r.script[1:]
	return next(conn)
}

func peerRoot() state.Root {
	ginkgo.GinkgoHelper()
	parent, err := os.MkdirTemp("/tmp", "hp-peer-")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	ginkgo.DeferCleanup(os.RemoveAll, parent)
	root, err := state.Resolve(filepath.Join(parent, "state"))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return root
}

var _ = ginkgo.Describe("Task050PeerOwnership", ginkgo.Label("integration"), func() {
	ginkgo.It("closes a foreign-UID or unreadable peer before any byte and keeps serving same-user callers (V78)", func() {
		f := newAttributionFixture()
		socket := filepath.Join(filepath.Dir(f.root.Path), "peer.sock")
		listener, err := net.Listen("unix", socket)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var handled atomic.Int64
		routes := f.s.routes()
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handled.Add(1)
			routes.ServeHTTP(w, r)
		})}
		reader := &scriptedReader{script: []func(net.Conn) (uint32, error){
			func(net.Conn) (uint32, error) { return uint32(os.Getuid()) + 1, nil },
			nil,
			// The reader fails but reports the controller's own UID, so only the
			// error refuses this peer (D-CO-57, EE050C-01).
			func(net.Conn) (uint32, error) { return uint32(os.Getuid()), errors.New("credential unreadable") },
		}}
		reader.script[1] = platform.PeerCredentialReader()
		done := make(chan error, 1)
		go func() { done <- server.Serve(servingListener(listener, uint32(os.Getuid()), reader.read)) }()
		c := unixHTTPClient(socket)
		refused := func() {
			conn, err := net.Dial("unix", socket)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			defer conn.Close()
			// Nothing is written: a write after the close would fail with EPIPE.
			gomega.Expect(conn.SetReadDeadline(time.Now().Add(5 * time.Second))).To(gomega.Succeed())
			var one [1]byte
			n, err := conn.Read(one[:])
			gomega.Expect(n).To(gomega.BeZero())
			gomega.Expect(err).To(gomega.MatchError(io.EOF))
		}
		refused()
		gomega.Expect(profileGet(c, "/v1/hello").status).To(gomega.Equal(200))
		refused()
		gomega.Expect(profileGet(c, "/v1/hello").status).To(gomega.Equal(200))
		gomega.Expect(handled.Load()).To(gomega.Equal(int64(2)))
		gomega.Expect(server.Close()).To(gomega.Succeed())
		gomega.Expect(<-done).To(gomega.MatchError(http.ErrServerClosed))
	})

	ginkgo.It("serves unwrapped with path-permissions where the platform has no reader (D-CO-21 seam)", func() {
		f := newAttributionFixture()
		socket := filepath.Join(filepath.Dir(f.root.Path), "seam.sock")
		listener, err := net.Listen("unix", socket)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(servingListener(listener, uint32(os.Getuid()), nil)).To(gomega.BeIdenticalTo(listener))
		f.s.peerCheck = platform.PeerCheckPathPermissions
		server := &http.Server{Handler: f.s.routes()}
		done := make(chan error, 1)
		go func() { done <- server.Serve(servingListener(listener, uint32(os.Getuid()), nil)) }()
		c := unixHTTPClient(socket)
		gomega.Expect(profileGet(c, "/v1/hello").status).To(gomega.Equal(200))
		reply := profileGet(c, "/aquarium/v1/describe")
		gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.raw))
		var describe describeDocument
		gomega.Expect(json.Unmarshal(reply.raw, &describe)).To(gomega.Succeed())
		gomega.Expect(describe.PeerCheck).To(gomega.Equal("path-permissions"))
		gomega.Expect(server.Close()).To(gomega.Succeed())
		gomega.Expect(<-done).To(gomega.MatchError(http.ErrServerClosed))
	})

	ginkgo.It("installs the peer check in RunWithOptions: a foreign-UID peer is closed before any byte (D-CO-57)", func() {
		root := peerRoot()
		reader := &scriptedReader{script: []func(net.Conn) (uint32, error){
			func(net.Conn) (uint32, error) { return uint32(os.Getuid()) + 1, nil },
		}}
		previous := peerCredentialReader
		peerCredentialReader = func() func(net.Conn) (uint32, error) { return reader.read }
		ginkgo.DeferCleanup(func() { peerCredentialReader = previous })
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- RunWithOptions(ctx, root, Options{HostMACOSGuestLimit: 1, GlobalLimit: 1}) }()
		gomega.Eventually(func() error { _, err := os.Stat(root.SocketPath); return err }, 10*time.Second, 10*time.Millisecond).Should(gomega.Succeed())
		conn, err := net.Dial("unix", root.SocketPath)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer conn.Close()
		// An unwrapped server would hold the connection open waiting for a request.
		gomega.Expect(conn.SetReadDeadline(time.Now().Add(3 * time.Second))).To(gomega.Succeed())
		var one [1]byte
		n, err := conn.Read(one[:])
		gomega.Expect(n).To(gomega.BeZero())
		gomega.Expect(err).To(gomega.MatchError(io.EOF))
		gomega.Expect(reader.count()).To(gomega.Equal(1))
		c := unixHTTPClient(root.SocketPath)
		gomega.Expect(profileGet(c, "/v1/hello").status).To(gomega.Equal(200))
		gomega.Expect(reader.count()).To(gomega.Equal(2))
		cancel()
		gomega.Eventually(done, 10*time.Second).Should(gomega.Receive(gomega.BeNil()))
	})

	ginkgo.It("serves hello and describe over the real darwin wrapper in RunWithOptions and stops cleanly", func() {
		root := peerRoot()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- Run(ctx, root) }()
		gomega.Eventually(func() error { _, err := os.Stat(root.SocketPath); return err }, 10*time.Second, 10*time.Millisecond).Should(gomega.Succeed())
		c := unixHTTPClient(root.SocketPath)
		gomega.Expect(profileGet(c, "/v1/hello").status).To(gomega.Equal(200))
		reply := profileGet(c, "/aquarium/v1/describe")
		gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.raw))
		var describe describeDocument
		gomega.Expect(json.Unmarshal(reply.raw, &describe)).To(gomega.Succeed())
		gomega.Expect(describe.PeerCheck).To(gomega.Equal(platform.PeerCheckUID))
		info, err := os.Stat(root.SocketPath)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(info.Mode().Perm()).To(gomega.Equal(os.FileMode(0600)))
		info, err = os.Stat(root.Path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(info.Mode().Perm()).To(gomega.Equal(os.FileMode(0700)))
		cancel()
		gomega.Eventually(done, 10*time.Second).Should(gomega.Receive(gomega.BeNil()))
	})
})
