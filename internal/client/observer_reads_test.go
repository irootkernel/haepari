package client

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// queryTransport answers every call with an empty object and keeps each
// request target, so query bytes can be compared exactly.
type queryTransport struct {
	targets []string
}

func (t *queryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.targets = append(t.targets, r.URL.Path+"?"+r.URL.RawQuery)
	raw := `{"schema":"haepari.envelope/v1","operation":"fixture","ok":true,"data":{}}`
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader([]byte(raw))), Request: r}, nil
}

func observerClient(capabilities ...string) (*Client, *queryTransport) {
	transport := &queryTransport{}
	return &Client{http: &http.Client{Transport: transport}, Hello: Handshake{InstallationID: "fixture", Capabilities: capabilities}}, transport
}

var _ = ginkgo.Describe("Task048ObserverReadsClient", ginkgo.Label("unit"), func() {
	ctx := context.Background()

	ginkgo.It("keeps the legacy request bytes and adds only the literal opt-ins", func() {
		c, transport := observerClient("managed-execution/v1", "advisory-lock/v1", managed.ObserverReadsCapability)
		_, _, err := c.Jobs(ctx, managed.JobsQuery{Limit: 50})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.Jobs(ctx, managed.JobsQuery{Limit: 50, Active: true})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AttributedJobs(ctx, managed.JobsQuery{Limit: 50, Resource: "local-a"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.Inspect(ctx, "job-1")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.InspectAttributed(ctx, "job-1")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.LocksPage(ctx, "review", "", 50)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.LocksQueryPage(ctx, managed.LocksQuery{LockID: "review", Limit: 50})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.LocksQueryPage(ctx, managed.LocksQuery{Limit: 50, Active: true})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AttributedLocksPage(ctx, managed.LocksQuery{Limit: 50, Cursor: "c", Active: true})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(transport.targets).To(gomega.Equal([]string{
			"/v1/jobs?cursor=&limit=50&resource=&state=",
			"/v1/jobs?active=1&cursor=&limit=50&resource=&state=",
			"/v1/jobs?attribution=1&cursor=&limit=50&resource=local-a&state=",
			"/v1/jobs/job-1?",
			"/v1/jobs/job-1?attribution=1",
			"/v1/locks?limit=50&lock=review",
			"/v1/locks?limit=50&lock=review",
			"/v1/locks?active=1&limit=50",
			"/v1/locks?active=1&attribution=1&cursor=c&limit=50",
		}))
	})

	ginkgo.It("refuses every opt-in before any request when observer-reads/v1 is missing", func() {
		c, transport := observerClient("managed-execution/v1", "advisory-lock/v1", managed.ContextRefsCapability)
		message := "The selected controller did not advertise observer-reads/v1."
		_, _, err := c.Jobs(ctx, managed.JobsQuery{Limit: 50, Active: true})
		expectUnsupported(err, message)
		_, _, err = c.AttributedJobs(ctx, managed.JobsQuery{Limit: 50})
		expectUnsupported(err, message)
		_, _, err = c.InspectAttributed(ctx, "job-1")
		expectUnsupported(err, message)
		_, _, err = c.LocksQueryPage(ctx, managed.LocksQuery{Limit: 50, Active: true})
		expectUnsupported(err, message)
		_, _, err = c.AttributedLocksPage(ctx, managed.LocksQuery{Limit: 50})
		expectUnsupported(err, message)
		gomega.Expect(transport.targets).To(gomega.BeEmpty())
		_, _, err = c.Jobs(ctx, managed.JobsQuery{Limit: 50})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.LocksQueryPage(ctx, managed.LocksQuery{Limit: 50})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(transport.targets).To(gomega.HaveLen(2))
	})

	ginkgo.It("keeps the advisory-lock refusal first on lock reads", func() {
		c, transport := observerClient("managed-execution/v1", managed.ObserverReadsCapability)
		message := "The selected controller did not advertise advisory-lock/v1."
		_, _, err := c.LocksQueryPage(ctx, managed.LocksQuery{Limit: 50, Active: true})
		expectUnsupported(err, message)
		_, _, err = c.AttributedLocksPage(ctx, managed.LocksQuery{Limit: 50})
		expectUnsupported(err, message)
		c, _ = observerClient("managed-execution/v1")
		_, _, err = c.AttributedLocksPage(ctx, managed.LocksQuery{Limit: 50, Active: true})
		expectUnsupported(err, message)
		gomega.Expect(transport.targets).To(gomega.BeEmpty())
	})
})
