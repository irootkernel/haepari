package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// recordingTransport answers every call with a fixed envelope and keeps each
// request body for byte comparison.
type recordingTransport struct {
	bodies [][]byte
	data   string
}

func (t *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	t.bodies = append(t.bodies, body)
	raw := `{"schema":"haepari.envelope/v1","operation":"fixture","ok":true,"data":` + t.data + `}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader([]byte(raw))), Request: r}, nil
}

func contextRefsClient(capabilities ...string) (*Client, *recordingTransport) {
	transport := &recordingTransport{data: `{}`}
	return &Client{http: &http.Client{Transport: transport}, Hello: Handshake{InstallationID: "fixture", Capabilities: capabilities}}, transport
}

func expectUnsupported(err error, message string) {
	ginkgo.GinkgoHelper()
	var issue *Issue
	gomega.Expect(errors.As(err, &issue)).To(gomega.BeTrue())
	gomega.Expect(issue.Code).To(gomega.Equal("UNSUPPORTED"))
	gomega.Expect(issue.Message).To(gomega.Equal(message))
	gomega.Expect(issue.Retry).To(gomega.Equal("none"))
}

var _ = ginkgo.Describe("ContextRefsClient", ginkgo.Label("unit"), func() {
	ctx := context.Background()
	spec := []byte(`{"schema":"haepari.job/v1"}`)
	lock := managed.LockAcquireRequest{LockID: "lock", RequestKey: "key", Holder: "owner"}
	refs := []string{"aq:git:repo:bbb", "aq:git:repo:aaa"}

	ginkgo.It("refuses refs before any request when attribution/v1 is missing", func() {
		c, transport := contextRefsClient("managed-execution/v1", "advisory-lock/v1")
		gomega.Expect(c.Supports("advisory-lock/v1")).To(gomega.BeTrue())
		gomega.Expect(c.Supports(managed.ContextRefsCapability)).To(gomega.BeFalse())
		_, _, err := c.SubmitWithContextRefs(ctx, spec, "key", refs)
		expectUnsupported(err, "The selected controller did not advertise attribution/v1.")
		_, _, err = c.AcquireLockWithContextRefs(ctx, lock, refs)
		expectUnsupported(err, "The selected controller did not advertise attribution/v1.")
		gomega.Expect(transport.bodies).To(gomega.BeEmpty())
	})

	ginkgo.It("sends byte-identical bodies without refs", func() {
		c, transport := contextRefsClient("managed-execution/v1", "advisory-lock/v1")
		_, _, err := c.Submit(ctx, spec, "key")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.SubmitWithContextRefs(ctx, spec, "key", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AcquireLock(ctx, lock)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AcquireLockWithContextRefs(ctx, lock, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(transport.bodies).To(gomega.HaveLen(4))
		gomega.Expect(string(transport.bodies[0])).To(gomega.Equal(`{"request_key":"key","spec":{"schema":"haepari.job/v1"}}`))
		gomega.Expect(transport.bodies[1]).To(gomega.Equal(transport.bodies[0]))
		gomega.Expect(string(transport.bodies[2])).To(gomega.Equal(`{"lock_id":"lock","request_key":"key","holder":"owner"}`))
		gomega.Expect(transport.bodies[3]).To(gomega.Equal(transport.bodies[2]))
	})

	ginkgo.It("sends refs in order beside the unchanged fields when advertised", func() {
		c, transport := contextRefsClient("managed-execution/v1", "advisory-lock/v1", managed.ContextRefsCapability)
		_, _, err := c.SubmitWithContextRefs(ctx, spec, "key", refs)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AcquireLockWithContextRefs(ctx, lock, refs)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(transport.bodies[0])).To(gomega.Equal(`{"context_refs":["aq:git:repo:bbb","aq:git:repo:aaa"],"request_key":"key","spec":{"schema":"haepari.job/v1"}}`))
		gomega.Expect(string(transport.bodies[1])).To(gomega.Equal(`{"lock_id":"lock","request_key":"key","holder":"owner","context_refs":["aq:git:repo:bbb","aq:git:repo:aaa"]}`))
		var fields map[string]json.RawMessage
		gomega.Expect(json.Unmarshal(transport.bodies[1], &fields)).To(gomega.Succeed())
		gomega.Expect(fields).To(gomega.HaveLen(4))
	})

	ginkgo.It("keeps the advisory-lock refusal first", func() {
		c, transport := contextRefsClient("managed-execution/v1", managed.ContextRefsCapability)
		_, _, err := c.AcquireLockWithContextRefs(ctx, lock, refs)
		expectUnsupported(err, "The selected controller did not advertise advisory-lock/v1.")
		old, _ := contextRefsClient("managed-execution/v1")
		_, _, err = old.AcquireLockWithContextRefs(ctx, lock, refs)
		expectUnsupported(err, "The selected controller did not advertise advisory-lock/v1.")
		gomega.Expect(transport.bodies).To(gomega.BeEmpty())
	})
})
