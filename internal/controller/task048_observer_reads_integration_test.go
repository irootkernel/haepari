//go:build integration

package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
	"unicode/utf8"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// Frozen copies of the v0.1.1 read shapes, as a strict older consumer such as
// the Mulgae ListLocks adapter decodes them. They must not follow the
// current types.
type v011LockRequest struct {
	InstallationID   string     `json:"installation_id"`
	LockID           string     `json:"lock_id"`
	RequestID        string     `json:"request_id"`
	RequestKey       string     `json:"request_key"`
	Holder           string     `json:"holder"`
	State            string     `json:"state"`
	Sequence         int64      `json:"sequence"`
	GrantID          string     `json:"grant_id,omitempty"`
	Generation       int64      `json:"generation,omitempty"`
	Slot             int        `json:"slot"`
	QueuedAt         time.Time  `json:"queued_at"`
	QueueDeadline    *time.Time `json:"queue_deadline,omitempty"`
	GrantedAt        *time.Time `json:"granted_at,omitempty"`
	LivenessDeadline *time.Time `json:"liveness_deadline,omitempty"`
	MaxHoldDeadline  *time.Time `json:"max_hold_deadline,omitempty"`
	LivenessSeconds  int64      `json:"liveness_seconds,omitempty"`
	MaxHoldSeconds   int64      `json:"max_hold_seconds,omitempty"`
	EndedAt          *time.Time `json:"ended_at,omitempty"`
	Reason           string     `json:"reason,omitempty"`
	Forced           bool       `json:"forced,omitempty"`
}
type v011LockList struct {
	InstallationID string            `json:"installation_id"`
	Now            time.Time         `json:"now"`
	Requests       []v011LockRequest `json:"requests"`
	More           bool              `json:"more,omitempty"`
	NextCursor     string            `json:"next_cursor,omitempty"`
}
type v011LockReply struct {
	Receipt struct {
		Operation  string    `json:"operation"`
		RequestID  string    `json:"request_id"`
		GrantID    string    `json:"grant_id,omitempty"`
		State      string    `json:"state"`
		RecordedAt time.Time `json:"recorded_at"`
		Force      bool      `json:"force,omitempty"`
		Reason     string    `json:"reason,omitempty"`
	} `json:"receipt"`
	Current v011LockRequest `json:"current"`
}
type v011JobEntry struct {
	Receipt       json.RawMessage `json:"receipt"`
	QueuePosition int64           `json:"queue_position,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
}
type v011JobsPage struct {
	Jobs       []v011JobEntry `json:"jobs"`
	NextCursor string         `json:"next_cursor,omitempty"`
	More       bool           `json:"more"`
}
type v011Inspection struct {
	Receipt       json.RawMessage `json:"receipt"`
	Result        json.RawMessage `json:"result,omitempty"`
	QueueBlocker  json.RawMessage `json:"queue_blocker,omitempty"`
	Supplementary json.RawMessage `json:"supplementary,omitempty"`
}

// duplicateKey walks raw JSON and reports the first repeated object key.
func duplicateKey(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			if seen[key.(string)] {
				return fmt.Errorf("duplicate key %q", key)
			}
			seen[key.(string)] = true
			if err := duplicateKey(decoder); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := duplicateKey(decoder); err != nil {
				return err
			}
		}
	}
	_, err = decoder.Token()
	return err
}

// strictDecode is a closed v0.1.1 consumer: valid UTF-8, no duplicate keys,
// no unknown fields and no trailing data.
func strictDecode(raw []byte, target any) error {
	if !utf8.Valid(raw) {
		return errors.New("invalid UTF-8")
	}
	if err := duplicateKey(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func expectStrictLegacy(raw []byte, target any) {
	ginkgo.GinkgoHelper()
	gomega.Expect(strictDecode(raw, target)).To(gomega.Succeed(), string(raw))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring(`"suite"`))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring(`"context_refs"`))
}

type observerReply struct {
	status int
	env    client.Envelope
	raw    []byte
}

func (f *attributionFixture) observerGet(path string, headers ...string) observerReply {
	ginkgo.GinkgoHelper()
	return f.observerDo("GET", path, nil, headers...)
}

func (f *attributionFixture) observerDo(method, path string, body []byte, headers ...string) observerReply {
	ginkgo.GinkgoHelper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, f.server.URL+path, reader)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	request.Header.Set("X-Haepari-Protocol", protocol)
	request.Header.Set("X-Haepari-Protocol-Min", "1")
	request.Header.Set("X-Haepari-Protocol-Max", "1")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := http.DefaultClient.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	reply := observerReply{status: response.StatusCode, raw: raw}
	gomega.Expect(json.Unmarshal(raw, &reply.env)).To(gomega.Succeed(), string(raw))
	return reply
}

func expectObserverInvalid(reply observerReply, label string) {
	ginkgo.GinkgoHelper()
	gomega.Expect(reply.status).To(gomega.Equal(400), label)
	gomega.Expect(reply.env.Error).NotTo(gomega.BeNil(), label)
	gomega.Expect(reply.env.Error.Code).To(gomega.Equal("INVALID_REQUEST"), label)
	gomega.Expect(reply.env.Error.Retry).To(gomega.Equal("none"), label)
}

func expectStorageUnavailable(reply observerReply, label string) {
	ginkgo.GinkgoHelper()
	gomega.Expect(reply.status).To(gomega.Equal(503), label)
	gomega.Expect(reply.env.Error).NotTo(gomega.BeNil(), label)
	gomega.Expect(reply.env.Error.Code).To(gomega.Equal("STORAGE_UNAVAILABLE"), label)
	gomega.Expect(reply.env.Error.Retry).To(gomega.Equal("reconcile"), label)
}

// socketClient serves the fixture runtime on its own socket for the real Go
// client, which is how existing callers read.
func (f *attributionFixture) socketClient() *client.Client {
	t := ginkgo.GinkgoT()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: f.root.SocketPath, Net: "unix"})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(os.Chmod(f.root.SocketPath, 0600)).To(gomega.Succeed())
	server := &http.Server{Handler: f.s.routes()}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close(); <-done })
	c, err := client.Connect(context.Background(), f.root)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	t.Cleanup(c.Close)
	return c
}

func (f *attributionFixture) submitAttributed(key, refs string) managed.Receipt {
	ginkgo.GinkgoHelper()
	reply := f.post("/v1/jobs", f.submitBody(f.spec("observer"), key, refs))
	gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.data))
	var receipt managed.Receipt
	gomega.Expect(json.Unmarshal(reply.data, &receipt)).To(gomega.Succeed())
	return receipt
}

func (f *attributionFixture) acquireAttributed(lock, key, refs string) managed.LockReply {
	ginkgo.GinkgoHelper()
	body := `{"lock_id":"` + lock + `","request_key":"` + key + `","holder":"holder-` + key + `"`
	if refs != "" {
		body += `,"context_refs":` + refs
	}
	reply := f.post("/v1/locks/acquire", body+"}")
	gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.data))
	var current v011LockReply
	gomega.Expect(strictDecode(reply.data, &current)).To(gomega.Succeed(), string(reply.data))
	var parsed managed.LockReply
	gomega.Expect(json.Unmarshal(reply.data, &parsed)).To(gomega.Succeed())
	return parsed
}

func (f *attributionFixture) grantReference(reply managed.LockReply) string {
	raw, err := json.Marshal(managed.LockGrantReference{InstallationID: f.s.installationID(), LockID: reply.Current.LockID, GrantID: reply.Current.GrantID, Generation: reply.Current.Generation})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return string(raw)
}

var _ = ginkgo.Describe("Task048ObserverReadRoutes", ginkgo.Label("integration"), func() {
	ginkgo.It("accepts only the literal opt-ins and leaves the frozen inspect route untightened", func() {
		f := newAttributionFixture()
		receipt := f.submitAttributed("grammar-key", `["aq:git:repo:aaa"]`)
		f.acquireAttributed("review", "grammar-lock", `["aq:git:repo:bbb"]`)
		for _, base := range []string{"/v1/jobs?", "/v1/locks?"} {
			for _, query := range []string{"active=1", "attribution=1", "active=1&attribution=1", "attribution=1&active=1&limit=5"} {
				reply := f.observerGet(base + query)
				gomega.Expect(reply.status).To(gomega.Equal(200), base+query+" "+string(reply.raw))
			}
			for _, query := range []string{"active=0", "active=true", "active=", "active", "active=1&active=1", "active=01", "attribution=0", "attribution=", "attribution", "attribution=1&attribution=1", "attribution=yes"} {
				expectObserverInvalid(f.observerGet(base+query), base+query)
			}
		}
		expectObserverInvalid(f.observerGet("/v1/jobs?active=1&state=queued"), "active with a state")
		gomega.Expect(f.observerGet("/v1/jobs?active=1&state=").status).To(gomega.Equal(200))
		for _, query := range []string{"active=1", "attribution=1"} {
			expectObserverInvalid(f.observerGet("/v1/resources?"+query), "resources "+query)
		}

		path := "/v1/jobs/" + receipt.JobID
		plain := f.observerGet(path)
		gomega.Expect(plain.status).To(gomega.Equal(200))
		gomega.Expect(string(plain.env.Data)).NotTo(gomega.ContainSubstring(`"suite"`))
		for _, query := range []string{"?foo=bar", "?%zz", "?a=1;b=2", "?active=1", "?attribution=1;x=2"} {
			reply := f.observerGet(path + query)
			gomega.Expect(reply.status).To(gomega.Equal(200), query)
			gomega.Expect(string(reply.env.Data)).To(gomega.Equal(string(plain.env.Data)), query)
		}
		for _, query := range []string{"?attribution=0", "?attribution=", "?attribution=1&attribution=1", "?attribution=true"} {
			expectObserverInvalid(f.observerGet(path+query), "inspect "+query)
		}
		for _, query := range []string{"?attribution=1", "?attribution=1&foo=bar"} {
			reply := f.observerGet(path + query)
			gomega.Expect(reply.status).To(gomega.Equal(200), query)
			var data map[string]json.RawMessage
			gomega.Expect(json.Unmarshal(reply.env.Data, &data)).To(gomega.Succeed())
			gomega.Expect(string(data["suite"])).To(gomega.Equal(`"observer"`))
			gomega.Expect(string(data["context_refs"])).To(gomega.Equal(`["aq:git:repo:aaa"]`))
			delete(data, "suite")
			delete(data, "context_refs")
			legacy, err := json.Marshal(data)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(legacy).To(gomega.MatchJSON(plain.env.Data))
		}
		expectObserverInvalid(f.observerGet("/v1/jobs/"+receipt.JobID+"x?attribution=0"), "flag checked before lookup")
		missing := f.observerGet("/v1/jobs/missing-job?attribution=1")
		gomega.Expect(missing.status).To(gomega.Equal(404))
	})

	ginkgo.It("keeps existing callers on strict v0.1.1 decoders and refs only on attributed lock rows (R4-01)", func() {
		f := newAttributionFixture()
		gomega.Expect(f.s.ledger.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"aux","kind":"lock"}`))).To(gomega.Succeed())
		c := f.socketClient()
		ctx := context.Background()
		receipt := f.submitAttributed("legacy-key", `["aq:git:repo:aaa"]`)
		granted := f.acquireAttributed("review", "granted", `["aq:git:repo:bbb"]`)
		queued := f.acquireAttributed("review", "queued", ``)
		cancelled := f.acquireAttributed("review", "cancelled", `["aq:git:repo:ccc"]`)
		gomega.Expect([]string{granted.Current.State, queued.Current.State, cancelled.Current.State}).To(gomega.Equal([]string{"granted", "queued", "queued"}))

		_, envelope, err := c.Jobs(ctx, managed.JobsQuery{Limit: 50})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var jobs v011JobsPage
		expectStrictLegacy(envelope.Data, &jobs)
		gomega.Expect(jobs.Jobs).To(gomega.HaveLen(1))
		_, envelope, err = c.Inspect(ctx, receipt.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var inspection v011Inspection
		expectStrictLegacy(envelope.Data, &inspection)
		_, envelope, err = c.LocksPage(ctx, "review", "", 50)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var legacy v011LockList
		expectStrictLegacy(envelope.Data, &legacy)
		gomega.Expect(legacy.Requests).To(gomega.HaveLen(3))

		attributed := f.observerGet("/v1/locks?lock=review&limit=50&attribution=1")
		gomega.Expect(attributed.status).To(gomega.Equal(200))
		var closed v011LockList
		err = strictDecode(attributed.env.Data, &closed)
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring(`unknown field "context_refs"`)))
		var open managed.AttributedLockList
		gomega.Expect(json.Unmarshal(attributed.env.Data, &open)).To(gomega.Succeed())
		gomega.Expect(open.Requests).To(gomega.HaveLen(3))
		gomega.Expect(open.Requests[0].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:bbb"}))
		gomega.Expect(open.Requests[1].ContextRefs).To(gomega.BeNil())
		gomega.Expect(open.Requests[2].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:ccc"}))
		var rows struct {
			Requests []map[string]json.RawMessage `json:"requests"`
		}
		gomega.Expect(json.Unmarshal(attributed.env.Data, &rows)).To(gomega.Succeed())
		gomega.Expect(rows.Requests[1]).NotTo(gomega.HaveKey("context_refs"))

		// Every reply route for attributed requests keeps the closed shape.
		replies := []observerReply{
			f.observerGet("/v1/locks/requests/" + granted.Current.RequestID + "/wait?timeout=1s"),
			f.observerDo("POST", "/v1/locks/grants/"+granted.Current.GrantID+"/renew", []byte(`{}`)),
			f.observerDo("POST", "/v1/locks/requests/"+cancelled.Current.RequestID+"/cancel", []byte(`{}`)),
			f.observerDo("POST", "/v1/locks/grants/"+granted.Current.GrantID+"/release", []byte(`{}`)),
		}
		for i, reply := range replies {
			gomega.Expect(reply.status).To(gomega.Equal(200), "%d: %s", i, reply.raw)
			var closedReply v011LockReply
			expectStrictLegacy(reply.env.Data, &closedReply)
		}
	})

	ginkgo.It("keeps borrower checks and borrowed outcomes unchanged for attributed grants", func() {
		f := newAttributionFixture()
		gomega.Expect(f.s.ledger.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"aux","kind":"lock"}`))).To(gomega.Succeed())
		c := f.socketClient()
		ctx := context.Background()
		attributed := f.acquireAttributed("review", "attributed", `["aq:git:repo:aaa"]`)
		plain := f.acquireAttributed("aux", "plain", ``)
		type outcome struct {
			Status int
			Code   string
			State  string
		}
		observe := func(reply observerReply) outcome {
			o := outcome{Status: reply.status}
			if reply.env.Error != nil {
				o.Code = reply.env.Error.Code
			} else {
				var current v011LockReply
				expectStrictLegacy(reply.env.Data, &current)
				o.State = current.Current.State
			}
			return o
		}
		var outcomes [2][]outcome
		for i, parent := range []managed.LockReply{attributed, plain} {
			var ref managed.LockGrantReference
			gomega.Expect(json.Unmarshal([]byte(f.grantReference(parent)), &ref)).To(gomega.Succeed())
			checked, err := c.CheckLockGrant(ctx, ref, parent.Current.LockID)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(checked.RequestID).To(gomega.Equal(parent.Current.RequestID))
			header := f.grantReference(parent)
			outcomes[i] = []outcome{
				observe(f.observerGet("/v1/locks/requests/"+parent.Current.RequestID+"/wait?timeout=1s", managed.LockGrantHeader, header)),
				observe(f.observerDo("POST", "/v1/locks/grants/"+parent.Current.GrantID+"/renew", []byte(`{}`), managed.LockGrantHeader, header)),
			}
		}
		gomega.Expect(outcomes[0]).To(gomega.Equal(outcomes[1]))
		fmt.Fprintf(ginkgo.GinkgoWriter, "borrowed outcomes (wait, renew): %+v\n", outcomes[0])
	})

	ginkgo.It("projects suite and refs over HTTP after the Job is purged", func() {
		f := newAttributionFixture()
		receipt := f.submitAttributed("purge-key", `["aq:git:repo:aaa","aq:git:repo:bbb"]`)
		_, err := f.s.ledger.CancelQueued(receipt.JobID, receipt.JobRevision, "purge-cancel")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(f.s.ledger.RetainAdmissionTombstone(receipt.JobID)).To(gomega.Succeed())
		list := f.observerGet("/v1/jobs?attribution=1")
		gomega.Expect(list.status).To(gomega.Equal(200))
		var page managed.AttributedJobsPage
		gomega.Expect(json.Unmarshal(list.env.Data, &page)).To(gomega.Succeed())
		gomega.Expect(page.Jobs).To(gomega.HaveLen(1))
		gomega.Expect(page.Jobs[0].Receipt.ResultStatus).To(gomega.Equal("unavailable"))
		gomega.Expect(page.Jobs[0].Suite).To(gomega.Equal("observer"))
		gomega.Expect(page.Jobs[0].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:aaa", "aq:git:repo:bbb"}))
		inspect := f.observerGet("/v1/jobs/" + receipt.JobID + "?attribution=1")
		gomega.Expect(inspect.status).To(gomega.Equal(200))
		var data client.AttributedInspection
		gomega.Expect(json.Unmarshal(inspect.env.Data, &data)).To(gomega.Succeed())
		gomega.Expect(data.Suite).To(gomega.Equal("observer"))
		gomega.Expect(data.ContextRefs).To(gomega.Equal([]string{"aq:git:repo:aaa", "aq:git:repo:bbb"}))
		active := f.observerGet("/v1/jobs?active=1&attribution=1")
		gomega.Expect(active.status).To(gomega.Equal(200))
		gomega.Expect(string(active.env.Data)).To(gomega.Equal(`{"jobs":[],"more":false}`))
	})

	ginkgo.It("maps corrupt stored attribution to STORAGE_UNAVAILABLE and keeps legacy reads", func() {
		f := newAttributionFixture()
		receipt := f.submitAttributed("fault-key", `["aq:git:repo:aaa"]`)
		lock := f.acquireAttributed("review", "fault-lock", `["aq:git:repo:bbb"]`)
		_, err := f.db.Exec(`UPDATE managed_context_refs SET refs_json=CAST('[' AS BLOB) WHERE owner_kind='job' AND owner_id=?`, receipt.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		expectStorageUnavailable(f.observerGet("/v1/jobs?attribution=1"), "jobs.list")
		expectStorageUnavailable(f.observerGet("/v1/jobs?attribution=1&active=1"), "active jobs.list")
		expectStorageUnavailable(f.observerGet("/v1/jobs/"+receipt.JobID+"?attribution=1"), "inspect")
		gomega.Expect(f.observerGet("/v1/jobs").status).To(gomega.Equal(200))
		gomega.Expect(f.observerGet("/v1/jobs?active=1").status).To(gomega.Equal(200))
		gomega.Expect(f.observerGet("/v1/jobs/" + receipt.JobID).status).To(gomega.Equal(200))
		_, err = f.db.Exec(`UPDATE managed_context_refs SET refs_json=CAST('[' AS BLOB) WHERE owner_kind='lock' AND owner_id=?`, lock.Current.RequestID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		expectStorageUnavailable(f.observerGet("/v1/locks?attribution=1"), "locks.list")
		gomega.Expect(f.observerGet("/v1/locks?limit=50").status).To(gomega.Equal(200))
		gomega.Expect(f.observerGet("/v1/locks?active=1").status).To(gomega.Equal(200))
	})
})
