//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/irootkernel/haepari/internal/controller"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/snapshot"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// task048v011Row is the v0.1.1 lock row a strict older consumer decodes.
type task048v011Row struct {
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

// task048Closed decodes data with no unknown fields and no trailing bytes.
func task048Closed(raw json.RawMessage, target any) {
	ginkgo.GinkgoHelper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	gomega.Expect(decoder.Decode(target)).To(gomega.Succeed(), string(raw))
	_, err := decoder.Token()
	gomega.Expect(err).To(gomega.Equal(io.EOF), string(raw))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring(`"suite"`))
	gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring(`"context_refs"`))
}

func task048Data(args ...string) json.RawMessage {
	ginkgo.GinkgoHelper()
	code, stdout, stderr := task047CLI(args...)
	gomega.Expect(code).To(gomega.Equal(0), "%q: %s", args, stderr)
	gomega.Expect(stderr).To(gomega.BeEmpty(), "%q", args)
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	gomega.Expect(json.Unmarshal([]byte(stdout), &envelope)).To(gomega.Succeed(), stdout)
	return envelope.Data
}

var _ = ginkgo.Describe("Task048CLIObserverReads", ginkgo.Label("integration"), func() {
	ginkgo.It("shows attribution and active filters through the CLI and keeps the legacy output strict", func() {
		t := ginkgo.GinkgoT()
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("local controller requires Darwin arm64")
		}
		parent, err := os.MkdirTemp("/tmp", "hp-048-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		t.Cleanup(func() { _ = os.RemoveAll(parent) })
		root, err := state.Resolve(filepath.Join(parent, "state"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(root.Prepare()).To(gomega.Succeed())
		t.Setenv("HAEPARI_HOME", root.Path)
		os.Unsetenv("AQUARIUM_CONTEXT")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- controller.Run(ctx, root) }()
		defer func() {
			cancel()
			gomega.Expect(<-done).To(gomega.Succeed())
		}()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Lstat(root.SocketPath); err == nil {
				break
			}
			gomega.Expect(time.Now().Before(deadline)).To(gomega.BeTrue(), "controller socket did not appear")
			time.Sleep(10 * time.Millisecond)
		}

		write := func(name string, raw []byte) string {
			path := filepath.Join(parent, name)
			gomega.Expect(os.WriteFile(path, raw, 0600)).To(gomega.Succeed())
			return path
		}
		resource, err := json.Marshal(managed.ResourceSpec{Schema: "haepari.resource/v1", ID: "local-one", Kind: "local", ExecutionMode: "managed", Capacity: 1, Revision: 1, Adapter: managed.Adapter{QualificationReference: "isolated-development"}, Cleanup: &managed.CleanupPolicy{PolicyReference: "owned-workspace"}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		task048Data("resource", "register", "--file", write("resource.json", resource), "--json")
		task048Data("resource", "register", "--file", write("lock.json", []byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`)), "--json")
		// Paused, the resource keeps every submitted Job queued and current.
		task048Data("resource", "pause", "local-one", "--expected-revision", "1", "--json")

		source := filepath.Join(parent, "input")
		gomega.Expect(os.MkdirAll(filepath.Join(source, "source"), 0700)).To(gomega.Succeed())
		gomega.Expect(os.WriteFile(filepath.Join(source, "source", "input.txt"), []byte("input\n"), 0600)).To(gomega.Succeed())
		store, err := snapshot.OpenStore(root.Path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		sealed, err := store.Seal(context.Background(), source, []string{"source/input.txt"}, snapshot.Provenance{EvidenceClass: "development"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		digest := strings.Repeat("a", 64)
		job, err := json.Marshal(managed.JobSpec{Schema: "haepari.job/v1", ExecutionMode: "managed", ResourceID: "local-one", Mode: "auto", Suite: "observer", Input: managed.Input{Root: source, InventoryDigest: strings.TrimPrefix(sealed.Manifest.TreeSHA256, "sha256:"), SelectedFiles: []string{"source/input.txt"}}, Environment: managed.Environment{ProfileID: "local", ProfileDigest: digest}, Workload: managed.Workload{Argv: []string{"/usr/bin/true"}, CWD: "source", RequiredOutputs: []string{"results/out.txt"}}, Deadlines: managed.Deadlines{QueueSeconds: 600, PrepareSeconds: 30, RunSeconds: 30, CollectSeconds: 30, CleanupSeconds: 30}, Effects: managed.Effects{Mode: "offline", AuthorizationReference: "cli-observer"}, Provenance: managed.Provenance{CandidateDigest: digest, TestsDigest: digest, TargetProfileDigest: digest, EvidenceClass: "development"}})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		jobPath := write("job.json", job)
		var ids []string
		for _, submit := range [][]string{
			{"submit", "--spec", jobPath, "--request-key", "k1", "--json", "--context-ref", "aq:git:repo:s1"},
			{"submit", "--spec", jobPath, "--request-key", "k2", "--json"},
			{"submit", "--spec", jobPath, "--request-key", "k3", "--json", "--context-ref", "aq:git:repo:s3", "--context-ref", "aq:git:repo:s4"},
		} {
			var receipt managed.Receipt
			gomega.Expect(json.Unmarshal(task048Data(submit...), &receipt)).To(gomega.Succeed())
			gomega.Expect(receipt.JobState).To(gomega.Equal("queued"))
			ids = append(ids, receipt.JobID)
		}
		task048Data("lock", "acquire", "review", "--request-key", "l1", "--holder", "cli", "--json", "--context-ref", "aq:git:repo:l1")
		task048Data("lock", "acquire", "review", "--request-key", "l2", "--holder", "cli", "--json")

		var jobs managed.AttributedJobsPage
		gomega.Expect(json.Unmarshal(task048Data("jobs", "list", "--attribution", "--json"), &jobs)).To(gomega.Succeed())
		gomega.Expect(jobs.Jobs).To(gomega.HaveLen(3))
		gomega.Expect([]string{jobs.Jobs[0].Suite, jobs.Jobs[1].Suite, jobs.Jobs[2].Suite}).To(gomega.Equal([]string{"observer", "observer", "observer"}))
		gomega.Expect(jobs.Jobs[0].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:s1"}))
		gomega.Expect(jobs.Jobs[1].ContextRefs).To(gomega.BeNil())
		gomega.Expect(jobs.Jobs[2].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:s3", "aq:git:repo:s4"}))
		gomega.Expect([]int64{jobs.Jobs[0].QueuePosition, jobs.Jobs[1].QueuePosition, jobs.Jobs[2].QueuePosition}).To(gomega.Equal([]int64{1, 2, 3}))
		var inspection struct {
			Suite       string   `json:"suite"`
			ContextRefs []string `json:"context_refs"`
		}
		gomega.Expect(json.Unmarshal(task048Data("inspect", ids[0], "--attribution", "--json"), &inspection)).To(gomega.Succeed())
		gomega.Expect(inspection.Suite).To(gomega.Equal("observer"))
		gomega.Expect(inspection.ContextRefs).To(gomega.Equal([]string{"aq:git:repo:s1"}))
		var locks managed.AttributedLockList
		gomega.Expect(json.Unmarshal(task048Data("locks", "list", "--active", "--attribution", "--json"), &locks)).To(gomega.Succeed())
		gomega.Expect(locks.Requests).To(gomega.HaveLen(2))
		gomega.Expect([]string{locks.Requests[0].State, locks.Requests[1].State}).To(gomega.Equal([]string{"granted", "queued"}))
		gomega.Expect(locks.Requests[0].ContextRefs).To(gomega.Equal([]string{"aq:git:repo:l1"}))
		gomega.Expect(locks.Requests[1].ContextRefs).To(gomega.BeNil())

		var legacyJobs struct {
			Jobs []struct {
				Receipt       json.RawMessage `json:"receipt"`
				QueuePosition int64           `json:"queue_position,omitempty"`
				Result        json.RawMessage `json:"result,omitempty"`
			} `json:"jobs"`
			NextCursor string `json:"next_cursor,omitempty"`
			More       bool   `json:"more"`
		}
		task048Closed(task048Data("jobs", "list", "--json"), &legacyJobs)
		gomega.Expect(legacyJobs.Jobs).To(gomega.HaveLen(3))
		var legacyInspection struct {
			Receipt       json.RawMessage `json:"receipt"`
			Result        json.RawMessage `json:"result,omitempty"`
			QueueBlocker  json.RawMessage `json:"queue_blocker,omitempty"`
			Supplementary json.RawMessage `json:"supplementary,omitempty"`
		}
		task048Closed(task048Data("inspect", ids[0], "--json"), &legacyInspection)
		var legacyLocks struct {
			InstallationID string           `json:"installation_id"`
			Now            time.Time        `json:"now"`
			Requests       []task048v011Row `json:"requests"`
			More           bool             `json:"more,omitempty"`
			NextCursor     string           `json:"next_cursor,omitempty"`
		}
		task048Closed(task048Data("locks", "list", "--json"), &legacyLocks)
		gomega.Expect(legacyLocks.Requests).To(gomega.HaveLen(2))

		var walked []string
		cursor := ""
		for pages := 1; ; pages++ {
			gomega.Expect(pages).To(gomega.BeNumerically("<=", 3))
			args := []string{"jobs", "list", "--active", "--limit", "1", "--json"}
			if cursor != "" {
				args = append(args, "--cursor", cursor)
			}
			var page managed.JobsPage
			gomega.Expect(json.Unmarshal(task048Data(args...), &page)).To(gomega.Succeed())
			for _, entry := range page.Jobs {
				walked = append(walked, entry.Receipt.JobID)
			}
			if !page.More {
				break
			}
			cursor = page.NextCursor
		}
		gomega.Expect(walked).To(gomega.Equal(ids))
	})
})
