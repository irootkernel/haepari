package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// changesTransport answers every request with one canned body, or blocks
// until the request context ends when body is empty.
type changesTransport struct {
	body    string
	queries []string
}

func (t *changesTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.queries = append(t.queries, r.URL.Path+"?"+r.URL.RawQuery)
	if t.body == "" {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(t.body)), Request: r}, nil
}

func changesClient(t *changesTransport, capabilities ...string) *Client {
	return &Client{http: &http.Client{Transport: t}, Hello: Handshake{InstallationID: "local-x", Capabilities: capabilities}}
}

func changesReply(data string) string {
	return `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":` + data + "}\n"
}

var _ = ginkgo.Describe("Task049WaitChanges", ginkgo.Label("unit"), func() {
	epoch := strings.Repeat("0123456789abcdef", 2)
	ctx := context.Background()

	ginkgo.It("refuses a missing capability, an out-of-range timeout or a bad epoch before any request", func() {
		t := &changesTransport{body: changesReply(`{"epoch":"` + epoch + `","generation":1}`)}
		_, envelope, err := changesClient(t, "managed-execution/v1").WaitChanges(ctx, nil, time.Second)
		var issue *Issue
		gomega.Expect(errors.As(err, &issue)).To(gomega.BeTrue())
		gomega.Expect(issue.Code).To(gomega.Equal("UNSUPPORTED"))
		gomega.Expect(issue.Message).To(gomega.Equal("The selected controller did not advertise controller-observation/v1."))
		gomega.Expect(envelope).To(gomega.Equal(Envelope{}))
		c := changesClient(t, managed.ControllerObservationCapability)
		for _, timeout := range []time.Duration{-time.Nanosecond, managed.MaxChangesWait + time.Nanosecond} {
			_, _, err = c.WaitChanges(ctx, nil, timeout)
			gomega.Expect(err).To(gomega.MatchError(managed.ErrInvalid), timeout.String())
		}
		for _, bad := range []string{"", strings.ToUpper(epoch), epoch[:31]} {
			_, _, err = c.WaitChanges(ctx, &managed.ChangeMarker{Epoch: bad, Generation: 1}, time.Second)
			gomega.Expect(err).To(gomega.MatchError(managed.ErrInvalid), bad)
		}
		gomega.Expect(t.queries).To(gomega.BeEmpty())
	})

	ginkgo.It("sends the exact query and decodes a valid reply", func() {
		t := &changesTransport{body: changesReply(`{"epoch":"` + epoch + `","generation":18446744073709551615}`)}
		c := changesClient(t, managed.ControllerObservationCapability)
		marker, envelope, err := c.WaitChanges(ctx, nil, managed.DefaultChangesWait)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marker).To(gomega.Equal(managed.ChangeMarker{Epoch: epoch, Generation: 18446744073709551615}))
		gomega.Expect(envelope.Operation).To(gomega.Equal("changes.wait"))
		_, _, err = c.WaitChanges(ctx, &managed.ChangeMarker{Epoch: epoch, Generation: 7}, 0)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(t.queries).To(gomega.Equal([]string{
			"/v1/changes/wait?after=none&timeout=25s",
			"/v1/changes/wait?after=" + epoch + "%3A7&timeout=0s",
		}))
	})

	ginkgo.It("returns ErrInvalidChangeMarker and no envelope for invalid marker data", func() {
		other := strings.Repeat("f", 32)
		after := &managed.ChangeMarker{Epoch: epoch, Generation: 5}
		for label, body := range map[string]string{
			"operation":       `{"schema":"haepari.envelope/v1","operation":"wait","ok":true,"data":{"epoch":"` + epoch + `","generation":6}}`,
			"extra key":       changesReply(`{"epoch":"` + epoch + `","generation":6,"x":1}`),
			"missing key":     changesReply(`{"epoch":"` + epoch + `"}`),
			"string":          changesReply(`{"epoch":"` + epoch + `","generation":"6"}`),
			"float":           changesReply(`{"epoch":"` + epoch + `","generation":6.0}`),
			"exponent":        changesReply(`{"epoch":"` + epoch + `","generation":6e0}`),
			"negative":        changesReply(`{"epoch":"` + epoch + `","generation":-6}`),
			"overflow":        changesReply(`{"epoch":"` + epoch + `","generation":18446744073709551616}`),
			"uppercase epoch": changesReply(`{"epoch":"` + strings.ToUpper(other) + `","generation":6}`),
			"short epoch":     changesReply(`{"epoch":"` + other[:31] + `","generation":6}`),
			"epoch number":    changesReply(`{"epoch":12,"generation":6}`),
			"not an object":   changesReply(`["` + epoch + `",6]`),
			"regression":      changesReply(`{"epoch":"` + epoch + `","generation":4}`),
		} {
			t := &changesTransport{body: body}
			marker, envelope, err := changesClient(t, managed.ControllerObservationCapability).WaitChanges(ctx, after, time.Second)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalidChangeMarker), label)
			gomega.Expect(errors.Is(err, managed.ErrInvalid)).To(gomega.BeFalse(), label)
			gomega.Expect(marker).To(gomega.Equal(managed.ChangeMarker{}), label)
			gomega.Expect(envelope).To(gomega.Equal(Envelope{}), label)
		}
		for label, body := range map[string]string{
			"another epoch":   changesReply(`{"epoch":"` + other + `","generation":0}`),
			"same generation": changesReply(`{"epoch":"` + epoch + `","generation":5}`),
		} {
			t := &changesTransport{body: body}
			_, _, err := changesClient(t, managed.ControllerObservationCapability).WaitChanges(ctx, after, time.Second)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), label)
		}
	})

	// The envelope decoder already refuses malformed JSON and duplicate keys
	// at any depth, so those keep the existing exit-2 ErrInvalid.
	ginkgo.It("keeps the existing envelope-level failures and error envelopes", func() {
		for label, body := range map[string]string{
			"not JSON":      "not json\n",
			"ok sans data":  `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true}`,
			"duplicate key": changesReply(`{"epoch":"` + epoch + `","generation":6,"generation":7}`),
			"leading zero":  changesReply(`{"epoch":"` + epoch + `","generation":06}`),
		} {
			t := &changesTransport{body: body}
			_, envelope, err := changesClient(t, managed.ControllerObservationCapability).WaitChanges(ctx, nil, time.Second)
			gomega.Expect(err).To(gomega.MatchError(managed.ErrInvalid), label)
			gomega.Expect(errors.Is(err, ErrInvalidChangeMarker)).To(gomega.BeFalse(), label)
			gomega.Expect(envelope).To(gomega.Equal(Envelope{}), label)
		}
		t := &changesTransport{body: `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":false,"error":{"code":"INVALID_REQUEST","message":"The request is malformed or unsafe.","retry":"none"}}`}
		_, envelope, err := changesClient(t, managed.ControllerObservationCapability).WaitChanges(ctx, nil, time.Second)
		var issue *Issue
		gomega.Expect(errors.As(err, &issue)).To(gomega.BeTrue())
		gomega.Expect(issue.Code).To(gomega.Equal("INVALID_REQUEST"))
		gomega.Expect(envelope.Schema).To(gomega.Equal("haepari.envelope/v1"))
	})

	ginkgo.It("bounds the request at the timeout plus the grace", func() {
		saved := changesWaitGrace
		changesWaitGrace = 50 * time.Millisecond
		defer func() { changesWaitGrace = saved }()
		t := &changesTransport{}
		start := time.Now()
		_, _, err := changesClient(t, managed.ControllerObservationCapability).WaitChanges(ctx, nil, 100*time.Millisecond)
		gomega.Expect(errors.Is(err, context.DeadlineExceeded)).To(gomega.BeTrue(), "%v", err)
		gomega.Expect(time.Since(start)).To(gomega.BeNumerically(">=", 150*time.Millisecond))
		gomega.Expect(time.Since(start)).To(gomega.BeNumerically("<", time.Second))
	})
})
