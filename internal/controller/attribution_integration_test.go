//go:build integration

package controller

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/snapshot"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/irootkernel/haepari/internal/store/sqlite"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

type attributionFixture struct {
	server *httptest.Server
	s      *runtimeServer
	db     *sql.DB
	root   state.Root
	source string
	tree   string
}

func newAttributionFixture() *attributionFixture {
	t := ginkgo.GinkgoT()
	parent, err := os.MkdirTemp("/tmp", "hp-attr-")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	root, err := state.Resolve(filepath.Join(parent, "state"))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(root.Prepare()).To(gomega.Succeed())
	gomega.Expect(os.Mkdir(filepath.Join(root.Path, "jobs"), 0700)).To(gomega.Succeed())
	db, err := sqlite.Open(root.DBPath)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	t.Cleanup(func() { _ = db.Close() })
	l, err := managed.NewLedger(db, 1)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	l.UseLegacyFixtureBounds()
	store, err := snapshot.OpenStore(root.Path)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	s, err := newRuntime(root, l, store)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	resource := managed.ResourceSpec{Schema: "haepari.resource/v1", ID: "local-a", Kind: "local", ExecutionMode: "managed", Capacity: 2, Revision: 1, Adapter: managed.Adapter{QualificationReference: "isolated-development"}, Cleanup: &managed.CleanupPolicy{PolicyReference: "owned-workspace"}}
	gomega.Expect(l.RegisterResource(mustJSONScheduling(resource))).To(gomega.Succeed())
	gomega.Expect(l.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))).To(gomega.Succeed())
	source := filepath.Join(parent, "input")
	gomega.Expect(os.MkdirAll(filepath.Join(source, "source"), 0700)).To(gomega.Succeed())
	gomega.Expect(os.WriteFile(filepath.Join(source, "source/input.txt"), []byte("sealed"), 0600)).To(gomega.Succeed())
	sealed, err := store.Seal(context.Background(), source, []string{"source/input.txt"}, snapshot.Provenance{EvidenceClass: "development"})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	server := httptest.NewServer(s.routes())
	t.Cleanup(server.Close)
	return &attributionFixture{server: server, s: s, db: db, root: root, source: source, tree: strings.TrimPrefix(sealed.Manifest.TreeSHA256, "sha256:")}
}

func (f *attributionFixture) spec(suite string) []byte {
	digest := strings.Repeat("a", 64)
	job := managed.JobSpec{Schema: "haepari.job/v1", ExecutionMode: "managed", ResourceID: "local-a", Mode: "auto", Suite: suite, Input: managed.Input{Root: f.source, InventoryDigest: f.tree, SelectedFiles: []string{"source/input.txt"}}, Environment: managed.Environment{ProfileID: "local", ProfileDigest: digest}, Workload: managed.Workload{Argv: []string{"/usr/bin/true"}, CWD: "source", RequiredOutputs: []string{"results/output.txt"}}, Deadlines: managed.Deadlines{QueueSeconds: 600, PrepareSeconds: 5, RunSeconds: 10, CollectSeconds: 3, CleanupSeconds: 2}, Effects: managed.Effects{Mode: "offline", AuthorizationReference: "isolated-attribution"}, Provenance: managed.Provenance{CandidateDigest: digest, TestsDigest: digest, TargetProfileDigest: digest, EvidenceClass: "development"}}
	return mustJSONScheduling(job)
}

type attributionReply struct {
	status int
	env    client.Envelope
	data   json.RawMessage
}

func (f *attributionFixture) post(path, body string, headers ...string) attributionReply {
	request, err := http.NewRequest("POST", f.server.URL+path, strings.NewReader(body))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	request.Header.Set("X-Haepari-Protocol", protocol)
	request.Header.Set("X-Haepari-Protocol-Min", "1")
	request.Header.Set("X-Haepari-Protocol-Max", "1")
	request.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := http.DefaultClient.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	var reply attributionReply
	reply.status = response.StatusCode
	gomega.Expect(json.Unmarshal(raw, &reply.env)).To(gomega.Succeed(), string(raw))
	reply.data = reply.env.Data
	return reply
}

func (f *attributionFixture) submitBody(spec []byte, key, refs string) string {
	body := `{"spec":` + string(spec) + `,"request_key":"` + key + `"`
	if refs != "" {
		body += `,"context_refs":` + refs
	}
	return body + "}"
}

func lockBody(key, refs string) string {
	body := `{"lock_id":"review","request_key":"` + key + `","holder":"holder-` + key + `"`
	if refs != "" {
		body += `,"context_refs":` + refs
	}
	return body + "}"
}

func (f *attributionFixture) refsRow(kind, id string) string {
	var raw string
	err := f.db.QueryRow(`SELECT CAST(refs_json AS TEXT) FROM managed_context_refs WHERE owner_kind=? AND owner_id=?`, kind, id).Scan(&raw)
	if err == sql.ErrNoRows {
		return ""
	}
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return raw
}

func (f *attributionFixture) count(table string) int {
	var n int
	gomega.Expect(f.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n)).To(gomega.Succeed())
	return n
}

func decodeClosedData(raw json.RawMessage, target any) {
	ginkgo.GinkgoHelper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	gomega.Expect(decoder.Decode(target)).To(gomega.Succeed(), string(raw))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring("context_refs"))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring("aq:git"))
}

func expectInvalidReply(reply attributionReply, label string) {
	ginkgo.GinkgoHelper()
	gomega.Expect(reply.status).To(gomega.Equal(400), label)
	gomega.Expect(reply.env.Error).NotTo(gomega.BeNil(), label)
	gomega.Expect(reply.env.Error.Code).To(gomega.Equal("INVALID_REQUEST"), label)
	gomega.Expect(reply.env.Error.Retry).To(gomega.Equal("none"), label)
}

func malformedContextRefs() []string {
	var seventeen []string
	for i := 0; i < managed.MaxContextRefs+1; i++ {
		seventeen = append(seventeen, fmt.Sprintf(`"aq:git:repo:r%d"`, i))
	}
	return []string{`null`, `[]`, `"aq:git:repo:a"`, `{}`, `[1]`, `[null]`, `[["aq:git:repo:a"]]`, "[" + strings.Join(seventeen, ",") + "]", `["aq:git:repo:a","aq:git:repo:a"]`, `["aq:Git:repo:x"]`, `["/Users/x/.git"]`, `[""]`}
}

var _ = ginkgo.Describe("AttributionRoutes", ginkgo.Label("integration"), func() {
	ginkgo.It("records refs on both create routes and keeps closed reply shapes", func() {
		f := newAttributionFixture()
		reply := f.post("/v1/jobs", f.submitBody(f.spec("routes"), "submit-key", `["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.data))
		var receipt managed.Receipt
		decodeClosedData(reply.data, &receipt)
		gomega.Expect(f.refsRow("job", receipt.JobID)).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))

		lock := f.post("/v1/locks/acquire", lockBody("lock-key", `["aq:git:repo:ccc"]`))
		gomega.Expect(lock.status).To(gomega.Equal(200), string(lock.data))
		var lockReply managed.LockReply
		decodeClosedData(lock.data, &lockReply)
		gomega.Expect(f.refsRow("lock", lockReply.Current.RequestID)).To(gomega.Equal(`["aq:git:repo:ccc"]`))

		status, raw := projectionRequest(f.server, "GET", "/v1/locks?lock=review&limit=50", nil)
		gomega.Expect(status).To(gomega.Equal(200))
		var envelope client.Envelope
		gomega.Expect(json.Unmarshal(raw, &envelope)).To(gomega.Succeed())
		var list managed.LockList
		decodeClosedData(envelope.Data, &list)
		gomega.Expect(list.Requests).To(gomega.HaveLen(1))
		gomega.Expect(list.Requests[0].RequestID).To(gomega.Equal(lockReply.Current.RequestID))
	})

	ginkgo.It("refuses malformed context_refs and duplicate keys without consuming the key", func() {
		f := newAttributionFixture()
		spec := f.spec("malformed")
		for _, refs := range malformedContextRefs() {
			expectInvalidReply(f.post("/v1/jobs", f.submitBody(spec, "malformed-key", refs)), refs)
			expectInvalidReply(f.post("/v1/locks/acquire", lockBody("malformed-key", refs)), refs)
		}
		duplicate := strings.TrimSuffix(f.submitBody(spec, "malformed-key", `["aq:git:repo:aaa"]`), "}") + `,"context_refs":["aq:git:repo:bbb"]}`
		expectInvalidReply(f.post("/v1/jobs", duplicate), "duplicate submit key")
		lockDuplicate := strings.TrimSuffix(lockBody("malformed-key", `["aq:git:repo:aaa"]`), "}") + `,"context_refs":["aq:git:repo:bbb"]}`
		expectInvalidReply(f.post("/v1/locks/acquire", lockDuplicate), "duplicate acquire key")
		for _, table := range []string{"managed_admissions", "managed_jobs", "managed_lock_requests", "managed_context_refs"} {
			gomega.Expect(f.count(table)).To(gomega.BeZero(), table)
		}
		gomega.Expect(f.post("/v1/jobs", f.submitBody(spec, "malformed-key", `["aq:git:repo:aaa"]`)).status).To(gomega.Equal(200))
		gomega.Expect(f.post("/v1/locks/acquire", lockBody("malformed-key", `["aq:git:repo:aaa"]`)).status).To(gomega.Equal(200))
	})

	ginkgo.It("refuses malformed refs on an existing key and replays valid resends byte for byte", func() {
		f := newAttributionFixture()
		spec := f.spec("existing")
		first := f.post("/v1/jobs", f.submitBody(spec, "existing-key", `["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		gomega.Expect(first.status).To(gomega.Equal(200))
		lock := f.post("/v1/locks/acquire", lockBody("existing-key", `["aq:git:repo:aaa"]`))
		gomega.Expect(lock.status).To(gomega.Equal(200))
		for _, refs := range []string{`null`, `[]`, `["bad"]`} {
			expectInvalidReply(f.post("/v1/jobs", f.submitBody(spec, "existing-key", refs)), refs)
			expectInvalidReply(f.post("/v1/locks/acquire", lockBody("existing-key", refs)), refs)
		}
		var replays []string
		for _, refs := range []string{`["aq:git:repo:ccc"]`, ``, `["aq:git:repo:bbb","aq:git:repo:aaa"]`} {
			replay := f.post("/v1/jobs", f.submitBody(spec, "existing-key", refs))
			gomega.Expect(replay.status).To(gomega.Equal(200))
			replays = append(replays, string(replay.data))
			lockReplay := f.post("/v1/locks/acquire", lockBody("existing-key", refs))
			gomega.Expect(lockReplay.status).To(gomega.Equal(200))
			var original, again managed.LockReply
			decodeClosedData(lock.data, &original)
			decodeClosedData(lockReplay.data, &again)
			gomega.Expect(again.Receipt).To(gomega.Equal(original.Receipt))
			gomega.Expect(again.Current.RequestID).To(gomega.Equal(original.Current.RequestID))
		}
		gomega.Expect(replays).To(gomega.Equal([]string{string(first.data), string(first.data), string(first.data)}))
		var receipt managed.Receipt
		decodeClosedData(first.data, &receipt)
		gomega.Expect(f.refsRow("job", receipt.JobID)).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		gomega.Expect(f.count("managed_context_refs")).To(gomega.Equal(2))
		gomega.Expect(f.count("managed_admissions")).To(gomega.Equal(1))
	})

	ginkgo.It("replays a purged admission with its tombstone receipt and no refs change", func() {
		f := newAttributionFixture()
		spec := f.spec("purged")
		first := f.post("/v1/jobs", f.submitBody(spec, "purged-key", `["aq:git:repo:aaa"]`))
		gomega.Expect(first.status).To(gomega.Equal(200))
		var receipt managed.Receipt
		decodeClosedData(first.data, &receipt)
		_, err := f.s.ledger.CancelQueued(receipt.JobID, receipt.JobRevision, "purged-cancel")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(f.s.ledger.RetainAdmissionTombstone(receipt.JobID)).To(gomega.Succeed())
		for _, table := range []string{"managed_job_inputs", "managed_runs", "managed_events", "managed_event_owners", "managed_event_progress", "managed_job_bounds", "managed_jobs"} {
			_, err := f.db.Exec("DELETE FROM " + table)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		}
		var replays []string
		for _, refs := range []string{`["aq:git:repo:ccc"]`, ``, `["aq:git:repo:aaa","aq:git:repo:bbb"]`} {
			replay := f.post("/v1/jobs", f.submitBody(spec, "purged-key", refs))
			gomega.Expect(replay.status).To(gomega.Equal(200), string(replay.data))
			replays = append(replays, string(replay.data))
		}
		gomega.Expect(replays[1]).To(gomega.Equal(replays[0]))
		gomega.Expect(replays[2]).To(gomega.Equal(replays[0]))
		var tombstone managed.Receipt
		decodeClosedData(json.RawMessage(replays[0]), &tombstone)
		gomega.Expect(tombstone.ResultStatus).To(gomega.Equal("unavailable"))
		gomega.Expect(tombstone.Admission).To(gomega.Equal(receipt.Admission))
		gomega.Expect(f.refsRow("job", receipt.JobID)).To(gomega.Equal(`["aq:git:repo:aaa"]`))
	})

	ginkgo.It("raises the read limit on POST /v1/jobs only", func() {
		within := func(limit, size int) error {
			body := `{"spec":"` + strings.Repeat("a", size-len(`{"spec":""}`)) + `"}`
			gomega.Expect(body).To(gomega.HaveLen(size))
			var input struct {
				Spec string `json:"spec"`
			}
			return decodeBodyWithin(httptest.NewRequest("POST", "/v1/jobs", strings.NewReader(body)), &input, limit)
		}
		gomega.Expect(within(maxSubmitBody, maxSubmitBody)).To(gomega.Succeed())
		gomega.Expect(within(maxSubmitBody, maxSubmitBody+1)).To(gomega.MatchError(managed.ErrInvalid))
		body := `{"spec":"` + strings.Repeat("a", 1<<20+4097-len(`{"spec":""}`)) + `"}`
		var input struct {
			Spec string `json:"spec"`
		}
		gomega.Expect(decodeBody(httptest.NewRequest("POST", "/v1/resources", strings.NewReader(body)), &input)).To(gomega.MatchError(managed.ErrInvalid))
		gomega.Expect(decodeBodyWithin(httptest.NewRequest("POST", "/v1/jobs", strings.NewReader(body)), &input, maxSubmitBody)).To(gomega.Succeed())

		// A near-limit spec with sixteen maximal refs exceeds the shared limit
		// and is admitted on the submit route.
		f := newAttributionFixture()
		spec := f.spec("limit")
		padded := append(append([]byte{}, spec[:len(spec)-1]...), []byte(strings.Repeat(" ", (1<<20)-16-len(spec)))...)
		padded = append(padded, '}')
		var refs []string
		for i := 0; i < managed.MaxContextRefs; i++ {
			ref := "aq:a" + strings.Repeat("b", 31) + ":c" + strings.Repeat("d", 31) + fmt.Sprintf(":E%02d", i)
			refs = append(refs, ref+strings.Repeat("f", managed.MaxContextRefBytes-len(ref)))
			gomega.Expect(managed.ValidContextRef(refs[i])).To(gomega.BeTrue())
		}
		encoded, err := json.Marshal(refs)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		large := f.submitBody(padded, "limit-key", string(encoded))
		gomega.Expect(len(large)).To(gomega.BeNumerically(">", 1<<20+4096))
		gomega.Expect(len(large)).To(gomega.BeNumerically("<=", maxSubmitBody))
		reply := f.post("/v1/jobs", large)
		gomega.Expect(reply.status).To(gomega.Equal(200), func() string { return fmt.Sprintf("%+v", reply.env) })
		over := f.submitBody(padded, "overs-key", string(encoded)) + strings.Repeat(" ", maxSubmitBody+1-len(large))
		gomega.Expect(over).To(gomega.HaveLen(maxSubmitBody + 1))
		expectInvalidReply(f.post("/v1/jobs", over), "over the submit limit")
		gomega.Expect(f.count("managed_admissions")).To(gomega.Equal(1))
		expectInvalidReply(f.post("/v1/resources", body), "over the shared limit")
	})

	ginkgo.It("keeps the borrowed-grant refusal with refs and creates nothing", func() {
		f := newAttributionFixture()
		parent := f.post("/v1/locks/acquire", lockBody("parent", ``))
		gomega.Expect(parent.status).To(gomega.Equal(200))
		var granted managed.LockReply
		decodeClosedData(parent.data, &granted)
		gomega.Expect(granted.Current.State).To(gomega.Equal("granted"))
		ref, err := json.Marshal(managed.LockGrantReference{InstallationID: f.s.installationID(), LockID: "review", GrantID: granted.Current.GrantID, Generation: granted.Current.Generation})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		reply := f.post("/v1/locks/acquire", lockBody("borrowed", `["aq:git:repo:aaa"]`), managed.LockGrantHeader, string(ref))
		gomega.Expect(reply.status).NotTo(gomega.Equal(200))
		gomega.Expect(reply.env.Error).NotTo(gomega.BeNil())
		gomega.Expect(reply.env.Error.Code).To(gomega.Equal("CONFLICT"))
		gomega.Expect(f.count("managed_lock_requests")).To(gomega.Equal(1))
		gomega.Expect(f.count("managed_context_refs")).To(gomega.BeZero())
	})

	ginkgo.It("does not broadcast a rejected create", func() {
		f := newAttributionFixture()
		changes := f.s.ledger.Changes()
		expectInvalidReply(f.post("/v1/jobs", f.submitBody(f.spec("quiet"), "quiet-key", `[]`)), "submit")
		expectInvalidReply(f.post("/v1/locks/acquire", lockBody("quiet-key", `["bad"]`)), "acquire")
		select {
		case <-changes:
			ginkgo.Fail("a rejected create broadcast a change")
		default:
		}
	})
})

var _ = ginkgo.Describe("AttributionIsolation", ginkgo.Label("integration"), func() {
	ginkgo.It("never reads AQUARIUM_CONTEXT in the client or passes it to a workload", func() {
		t := ginkgo.GinkgoT()
		t.Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":["aq:git:repo:abc"]}`)
		f := newAttributionFixture()
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: f.root.SocketPath, Net: "unix"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		server := &http.Server{Handler: f.s.routes()}
		done := make(chan error, 1)
		go func() { done <- server.Serve(listener) }()
		defer func() { _ = server.Close(); <-done }()
		c, err := client.Connect(context.Background(), f.root)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer c.Close()
		_, _, err = c.Submit(context.Background(), f.spec("isolated"), "isolated-key")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = c.AcquireLock(context.Background(), managed.LockAcquireRequest{LockID: "review", RequestKey: "isolated-key", Holder: "h"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(f.count("managed_context_refs")).To(gomega.BeZero())

		gomega.Expect(os.Getenv("AQUARIUM_CONTEXT")).NotTo(gomega.BeEmpty())
		script := `test -z "${AQUARIUM_CONTEXT+x}" || exit 9; mkdir -p ../results; printf isolated > ../results/output.txt`
		db, s, r, job, object := cancellationRuntime(t, script)
		defer db.Close()
		gomega.Expect(s.executeLocal(r, job, object, time.Now().Add(5*time.Second))).To(gomega.Succeed())
		result, err := s.ledger.Result(r.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(result.WorkloadOutcome)).To(gomega.Equal("pass"))
		gomega.Expect(result.FinalVerdict).To(gomega.Equal(managed.Pass))
	})
})
