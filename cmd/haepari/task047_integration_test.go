//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/irootkernel/haepari/internal/controller"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/snapshot"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/irootkernel/haepari/internal/store/sqlite"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

func task047CLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

var _ = ginkgo.Describe("Task047CLIAttribution", ginkgo.Label("integration"), func() {
	ginkgo.It("records explicit then ambient refs and replays byte for byte", func() {
		t := ginkgo.GinkgoT()
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("local controller requires Darwin arm64")
		}
		parent, err := os.MkdirTemp("/tmp", "hp-047-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		t.Cleanup(func() { _ = os.RemoveAll(parent) })
		root, err := state.Resolve(filepath.Join(parent, "state"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(root.Prepare()).To(gomega.Succeed())
		t.Setenv("HAEPARI_HOME", root.Path)
		source := filepath.Join(parent, "input")
		gomega.Expect(os.MkdirAll(filepath.Join(source, "source"), 0700)).To(gomega.Succeed())
		gomega.Expect(os.WriteFile(filepath.Join(source, "source", "input.txt"), []byte("input\n"), 0600)).To(gomega.Succeed())
		store, err := snapshot.OpenStore(root.Path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		sealed, err := store.Seal(context.Background(), source, []string{"source/input.txt"}, snapshot.Provenance{EvidenceClass: "development"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- controller.Run(ctx, root) }()
		stopped := false
		stop := func() {
			if !stopped {
				stopped = true
				cancel()
				gomega.Expect(<-done).To(gomega.Succeed())
			}
		}
		defer stop()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Lstat(root.SocketPath); err == nil {
				break
			}
			gomega.Expect(time.Now().Before(deadline)).To(gomega.BeTrue(), "controller socket did not appear")
			time.Sleep(10 * time.Millisecond)
		}

		write := func(name string, value any) string {
			raw, err := json.Marshal(value)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			path := filepath.Join(parent, name)
			gomega.Expect(os.WriteFile(path, raw, 0600)).To(gomega.Succeed())
			return path
		}
		resource := managed.ResourceSpec{Schema: "haepari.resource/v1", ID: "local-one", Kind: "local", ExecutionMode: "managed", Capacity: 1, Revision: 1, Adapter: managed.Adapter{QualificationReference: "isolated-development"}, Cleanup: &managed.CleanupPolicy{PolicyReference: "owned-workspace"}}
		code, _, stderr := task047CLI("resource", "register", "--file", write("resource.json", resource), "--json")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		lockPath := filepath.Join(parent, "lock.json")
		gomega.Expect(os.WriteFile(lockPath, []byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`), 0600)).To(gomega.Succeed())
		code, _, stderr = task047CLI("resource", "register", "--file", lockPath, "--json")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		digest := strings.Repeat("a", 64)
		job := managed.JobSpec{Schema: "haepari.job/v1", ExecutionMode: "managed", ResourceID: "local-one", Mode: "auto", Suite: "attribution", Input: managed.Input{Root: source, InventoryDigest: strings.TrimPrefix(sealed.Manifest.TreeSHA256, "sha256:"), SelectedFiles: []string{"source/input.txt"}}, Environment: managed.Environment{ProfileID: "local", ProfileDigest: digest}, Workload: managed.Workload{Argv: []string{"/bin/sh", "-c", "mkdir -p ../results; cat input.txt > ../results/out.txt"}, CWD: "source", RequiredOutputs: []string{"results/out.txt"}}, Deadlines: managed.Deadlines{QueueSeconds: 30, PrepareSeconds: 30, RunSeconds: 30, CollectSeconds: 30, CleanupSeconds: 30}, Effects: managed.Effects{Mode: "offline", AuthorizationReference: "cli-attribution"}, Provenance: managed.Provenance{CandidateDigest: digest, TestsDigest: digest, TargetProfileDigest: digest, EvidenceClass: "development"}}
		jobPath := write("job.json", job)

		// Unattributed twin first: the attributed run must exit and print alike.
		os.Unsetenv("AQUARIUM_CONTEXT")
		plainCode, plainOut, plainErr := task047CLI("run", "--spec", jobPath, "--request-key", "plain-run", "--json")
		gomega.Expect(plainCode).To(gomega.Equal(0), plainErr)
		gomega.Expect(plainErr).To(gomega.BeEmpty())

		t.Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":["aq:git:repo:amb","aq:git:repo:exp"]}`)
		runCode, runOut, runErr := task047CLI("run", "--spec", jobPath, "--request-key", "run-key", "--json", "--context-ref", "aq:git:repo:exp", "--context-ref", "aq:git:repo:x2")
		gomega.Expect(runCode).To(gomega.Equal(plainCode), runErr)
		gomega.Expect(runErr).To(gomega.BeEmpty())
		kinds := func(out string) []string {
			var got []string
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				var event struct {
					Schema string `json:"schema"`
					Kind   string `json:"kind"`
				}
				gomega.Expect(json.Unmarshal([]byte(line), &event)).To(gomega.Succeed(), line)
				got = append(got, event.Schema+":"+event.Kind)
			}
			return got
		}
		gomega.Expect(kinds(runOut)).To(gomega.Equal(kinds(plainOut)))
		var admission struct {
			Data managed.Receipt `json:"data"`
		}
		gomega.Expect(json.Unmarshal([]byte(strings.Split(runOut, "\n")[0]), &admission)).To(gomega.Succeed())
		runJob := admission.Data.JobID

		code, submitOut, stderr := task047CLI("submit", "--spec", jobPath, "--request-key", "submit-key", "--json", "--context-ref", "aq:git:repo:s1")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		gomega.Expect(stderr).To(gomega.BeEmpty())
		var submitted struct {
			Data managed.Receipt `json:"data"`
		}
		gomega.Expect(json.Unmarshal([]byte(submitOut), &submitted)).To(gomega.Succeed())

		code, lockOut, stderr := task047CLI("lock", "acquire", "review", "--request-key", "lock-key", "--holder", "cli", "--json", "--context-ref", "aq:git:repo:l1")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		gomega.Expect(stderr).To(gomega.BeEmpty())
		var acquired struct {
			Data managed.LockReply `json:"data"`
		}
		gomega.Expect(json.Unmarshal([]byte(lockOut), &acquired)).To(gomega.Succeed())
		gomega.Expect(acquired.Data.Current.State).To(gomega.Equal("granted"))
		code, _, stderr = task047CLI("lock", "release", acquired.Data.Current.GrantID, "--json")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		// Replay receipts report current occupancy, so let the queued Job
		// finish before comparing replays.
		code, _, stderr = task047CLI("wait", submitted.Data.JobID, "--timeout", "30s", "--json")
		gomega.Expect(code).To(gomega.Equal(0), stderr)

		// Replays of finished and ended requests print the same envelope
		// whatever refs accompany them.
		replay := func(ambient string, args ...string) (string, string) {
			if ambient == "" {
				os.Unsetenv("AQUARIUM_CONTEXT")
			} else {
				t.Setenv("AQUARIUM_CONTEXT", ambient)
			}
			code, out, stderr := task047CLI(args...)
			// An acquire replay of an ended request exits 4, as before TASK-047.
			expected := 0
			if args[0] == "lock" {
				expected = 4
			}
			gomega.Expect(code).To(gomega.Equal(expected), stderr)
			return out, stderr
		}
		jobReplay := []string{"submit", "--spec", jobPath, "--request-key", "run-key", "--json"}
		lockReplay := []string{"lock", "acquire", "review", "--request-key", "lock-key", "--holder", "cli", "--json"}
		baseJob, errOut := replay("", jobReplay...)
		gomega.Expect(errOut).To(gomega.BeEmpty())
		baseLock, errOut := replay("", lockReplay...)
		gomega.Expect(errOut).To(gomega.BeEmpty())
		for _, ambient := range []string{"", `{"v":1,"refs":["aq:git:repo:zzz"]}`} {
			for _, extra := range [][]string{nil, {"--context-ref", "aq:git:repo:other"}, {"--context-ref", "aq:git:repo:x2", "--context-ref", "aq:git:repo:exp"}} {
				out, errOut := replay(ambient, append(append([]string{}, jobReplay...), extra...)...)
				gomega.Expect(out).To(gomega.Equal(baseJob))
				gomega.Expect(errOut).To(gomega.BeEmpty())
				out, errOut = replay(ambient, append(append([]string{}, lockReplay...), extra...)...)
				gomega.Expect(out).To(gomega.Equal(baseLock))
				gomega.Expect(errOut).To(gomega.BeEmpty())
			}
		}
		out, errOut := replay(`{"v":1,"refs":["aq:git:repo:ok",5]}`, jobReplay...)
		gomega.Expect(errOut).To(gomega.Equal("haepari: AQUARIUM_CONTEXT: 1 invalid ref dropped\n"))
		gomega.Expect(out).To(gomega.Equal(baseJob))
		os.Unsetenv("AQUARIUM_CONTEXT")

		stop()
		db, err := sqlite.Open(root.DBPath)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer db.Close()
		rows := map[string]string{}
		result, err := db.Query(`SELECT owner_kind||':'||owner_id, CAST(refs_json AS TEXT) FROM managed_context_refs`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for result.Next() {
			var owner, refs string
			gomega.Expect(result.Scan(&owner, &refs)).To(gomega.Succeed())
			rows[owner] = refs
		}
		gomega.Expect(result.Err()).To(gomega.Succeed())
		result.Close()
		gomega.Expect(rows).To(gomega.Equal(map[string]string{
			"job:" + runJob:                           `["aq:git:repo:exp","aq:git:repo:x2","aq:git:repo:amb"]`,
			"job:" + submitted.Data.JobID:             `["aq:git:repo:s1","aq:git:repo:amb","aq:git:repo:exp"]`,
			"lock:" + acquired.Data.Current.RequestID: `["aq:git:repo:l1","aq:git:repo:amb","aq:git:repo:exp"]`,
		}))
	})
})
