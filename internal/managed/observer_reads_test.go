package managed

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// jsonTagNames lists the JSON key of every field of a struct type, in order.
func jsonTagNames(value any) []string {
	t := reflect.TypeOf(value)
	names := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		names = append(names, strings.Split(t.Field(i).Tag.Get("json"), ",")[0])
	}
	return names
}

var _ = ginkgo.Describe("Task048ObserverReadShapes", ginkgo.Label("unit"), func() {
	ginkgo.It("keeps legacy page cursors byte-identical and binds the active filter", func() {
		legacy := func(literal string) string { return base64.RawURLEncoding.EncodeToString([]byte(literal)) }
		gomega.Expect(encodePageCursor(pageCursor{Kind: "jobs", Installation: "local-x", Last: 1, Upper: 3})).
			To(gomega.Equal(legacy(`{"kind":"jobs","installation":"local-x","last":1,"upper":3}`)))
		gomega.Expect(encodePageCursor(pageCursor{Kind: "jobs", Installation: "local-x", State: "queued", Last: 1, Upper: 3})).
			To(gomega.Equal(legacy(`{"kind":"jobs","installation":"local-x","state":"queued","last":1,"upper":3}`)))
		gomega.Expect(encodePageCursor(pageCursor{Kind: "locks", Installation: "local-x", Resource: "review", Last: 2, Upper: 9})).
			To(gomega.Equal(legacy(`{"kind":"locks","installation":"local-x","resource":"review","last":2,"upper":9}`)))
		active := pageCursor{Kind: "jobs", Installation: "local-x", Resource: "local-a", Active: true, Last: 1, Upper: 3}
		gomega.Expect(encodePageCursor(active)).
			To(gomega.Equal(legacy(`{"kind":"jobs","installation":"local-x","resource":"local-a","active":true,"last":1,"upper":3}`)))
		decoded, err := decodePageCursor(encodePageCursor(active))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(decoded).To(gomega.Equal(active))
	})

	ginkgo.It("pins the frozen v0.1.1 field sets of every legacy read shape", func() {
		gomega.Expect(jsonTagNames(LockRequest{})).To(gomega.Equal([]string{"installation_id", "lock_id", "request_id", "request_key", "holder", "state", "sequence", "grant_id", "generation", "slot", "queued_at", "queue_deadline", "granted_at", "liveness_deadline", "max_hold_deadline", "liveness_seconds", "max_hold_seconds", "ended_at", "reason", "forced"}))
		gomega.Expect(jsonTagNames(LockList{})).To(gomega.Equal([]string{"installation_id", "now", "requests", "more", "next_cursor"}))
		gomega.Expect(jsonTagNames(LockReply{})).To(gomega.Equal([]string{"receipt", "current"}))
		gomega.Expect(jsonTagNames(LockReceipt{})).To(gomega.Equal([]string{"operation", "request_id", "grant_id", "state", "recorded_at", "force", "reason"}))
		gomega.Expect(jsonTagNames(JobEntry{})).To(gomega.Equal([]string{"receipt", "queue_position", "result"}))
		gomega.Expect(jsonTagNames(JobsPage{})).To(gomega.Equal([]string{"jobs", "next_cursor", "more"}))
		gomega.Expect(jsonTagNames(AttributedJobsPage{})).To(gomega.Equal(jsonTagNames(JobsPage{})))
		gomega.Expect(jsonTagNames(AttributedLockList{})).To(gomega.Equal(jsonTagNames(LockList{})))
	})

	ginkgo.It("marshals an unattributed embedded row to the legacy bytes and never writes an empty refs array", func() {
		now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		entry := JobEntry{Receipt: Receipt{JobID: "job-1", JobRevision: 2, JobState: "queued", ResourceID: "local-a", Slot: -1}, QueuePosition: 1}
		legacy, err := json.Marshal(entry)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, wrapped := range []AttributedJobEntry{{JobEntry: entry}, {JobEntry: entry, ContextRefs: []string{}}} {
			raw, err := json.Marshal(wrapped)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(string(raw)).To(gomega.Equal(string(legacy)))
		}
		raw, err := json.Marshal(AttributedJobEntry{JobEntry: entry, Suite: "vm", ContextRefs: []string{"aq:git:repo:aaa"}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(raw)).To(gomega.Equal(strings.TrimSuffix(string(legacy), "}") + `,"suite":"vm","context_refs":["aq:git:repo:aaa"]}`))

		request := LockRequest{InstallationID: "installation-x", LockID: "review", RequestID: strings.Repeat("a", 32), RequestKey: "k", Holder: "h", State: "queued", Sequence: 4, Slot: -1, QueuedAt: now}
		legacy, err = json.Marshal(request)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, wrapped := range []AttributedLockRequest{{LockRequest: request}, {LockRequest: request, ContextRefs: []string{}}} {
			raw, err := json.Marshal(wrapped)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(string(raw)).To(gomega.Equal(string(legacy)))
		}
		raw, err = json.Marshal(AttributedLockRequest{LockRequest: request, ContextRefs: []string{"aq:git:repo:aaa"}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(raw)).To(gomega.HaveSuffix(`,"context_refs":["aq:git:repo:aaa"]}`))

		list, err := json.Marshal(LockList{InstallationID: "installation-x", Now: now, Requests: []LockRequest{}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		attributed, err := json.Marshal(AttributedLockList{InstallationID: "installation-x", Now: now, Requests: []AttributedLockRequest{}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(attributed)).To(gomega.Equal(string(list)))
	})
})
