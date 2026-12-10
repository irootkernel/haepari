//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// task049Daemon runs a real daemon child on root and returns a function that
// sends sig and waits for the child to exit.
func task049Daemon(root string) func(syscall.Signal) {
	ginkgo.GinkgoHelper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "HAEPARI_TEST_DAEMON=1", "HAEPARI_HOME="+root)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	gomega.Expect(cmd.Start()).To(gomega.Succeed())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var once sync.Once
	stop := func(sig syscall.Signal) {
		once.Do(func() {
			gomega.Expect(cmd.Process.Signal(sig)).To(gomega.Succeed())
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				ginkgo.Fail("daemon did not stop: " + output.String())
			}
		})
	}
	ginkgo.DeferCleanup(func() {
		once.Do(func() {
			_ = cmd.Process.Kill()
			<-done
		})
	})
	socket := filepath.Join(root, "control.sock")
	gomega.Eventually(func() error { _, err := os.Lstat(socket); return err }, 10*time.Second, 10*time.Millisecond).Should(gomega.Succeed(), func() string { return output.String() })
	return stop
}

type task049CLIResult struct {
	code           int
	stdout, stderr string
	elapsed        time.Duration
}

func task049Run(args ...string) task049CLIResult {
	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := run(args, &stdout, &stderr)
	return task049CLIResult{code: code, stdout: stdout.String(), stderr: stderr.String(), elapsed: time.Since(start)}
}

func task049Decode(result task049CLIResult) managed.ChangeMarker {
	ginkgo.GinkgoHelper()
	gomega.Expect(result.code).To(gomega.Equal(0), result.stderr)
	var envelope struct {
		Operation string               `json:"operation"`
		Data      managed.ChangeMarker `json:"data"`
	}
	gomega.Expect(json.Unmarshal([]byte(result.stdout), &envelope)).To(gomega.Succeed(), result.stdout)
	gomega.Expect(envelope.Operation).To(gomega.Equal("changes.wait"))
	gomega.Expect(managed.ValidChangeEpoch(envelope.Data.Epoch)).To(gomega.BeTrue())
	return envelope.Data
}

var _ = ginkgo.Describe("Task049ChangesCLI", ginkgo.Label("integration"), func() {
	ginkgo.It("advertises the marker, starts a new epoch on restart, ends on stop and wakes on a commit", func() {
		t := ginkgo.GinkgoT()
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("bootstrap daemon requires Darwin arm64")
		}
		parent, err := os.MkdirTemp("/tmp", "hp-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		t.Cleanup(func() { _ = os.RemoveAll(parent) })
		root := filepath.Join(parent, "state")
		t.Setenv("HAEPARI_HOME", root)
		capabilities := task049Run("capabilities", "--json")
		gomega.Expect(capabilities.code).To(gomega.Equal(0))
		gomega.Expect(capabilities.stdout).To(gomega.ContainSubstring(`"controller-observation/v1"`))

		stop := task049Daemon(root)
		resolved, err := state.Resolve(root)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		c, err := client.Connect(context.Background(), resolved)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(c.Hello.Capabilities).To(gomega.ContainElement(managed.ControllerObservationCapability))
		c.Close()
		first := task049Decode(task049Run("changes", "wait", "--json"))
		stop(syscall.SIGTERM)

		stop = task049Daemon(root)
		restarted := task049Run("changes", "wait", "--after", first.String(), "--timeout", "60s", "--json")
		second := task049Decode(restarted)
		gomega.Expect(second.Epoch).NotTo(gomega.Equal(first.Epoch))
		gomega.Expect(restarted.elapsed).To(gomega.BeNumerically("<", 5*time.Second))

		// A commit wakes a waiting CLI with a higher generation.
		current := task049Decode(task049Run("changes", "wait", "--json"))
		woken := make(chan task049CLIResult, 1)
		go func() {
			defer ginkgo.GinkgoRecover()
			woken <- task049Run("changes", "wait", "--after", current.String(), "--timeout", "60s", "--json")
		}()
		resource := managed.ResourceSpec{Schema: "haepari.resource/v1", ID: "local-049", Kind: "local", ExecutionMode: "managed", Capacity: 1, Revision: 1, Adapter: managed.Adapter{QualificationReference: "cli-integration"}, Cleanup: &managed.CleanupPolicy{PolicyReference: "owned-workspace"}}
		raw, err := json.Marshal(resource)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		path := filepath.Join(parent, "resource.json")
		gomega.Expect(os.WriteFile(path, raw, 0600)).To(gomega.Succeed())
		registered := time.Now()
		register := task049Run("resource", "register", "--file", path, "--json")
		gomega.Expect(register.code).To(gomega.Equal(0), register.stderr)
		var result task049CLIResult
		gomega.Eventually(woken, 2*time.Second).Should(gomega.Receive(&result))
		gomega.Expect(time.Since(registered)).To(gomega.BeNumerically("<", 2*time.Second))
		next := task049Decode(result)
		gomega.Expect(next.Epoch).To(gomega.Equal(current.Epoch))
		gomega.Expect(next.Generation).To(gomega.BeNumerically(">", current.Generation))

		// A wait in flight when the daemon stops exits 6 with empty stdout.
		inFlight := make(chan task049CLIResult, 1)
		go func() {
			defer ginkgo.GinkgoRecover()
			inFlight <- task049Run("changes", "wait", "--after", next.String(), "--timeout", "60s", "--json")
		}()
		time.Sleep(300 * time.Millisecond)
		stopped := time.Now()
		stop(syscall.SIGTERM)
		gomega.Eventually(inFlight, 5*time.Second).Should(gomega.Receive(&result))
		gomega.Expect(time.Since(stopped)).To(gomega.BeNumerically("<", 5*time.Second))
		gomega.Expect(result.code).To(gomega.Equal(6), result.stderr)
		gomega.Expect(result.stdout).To(gomega.BeEmpty())
		gomega.Expect(result.stderr).NotTo(gomega.BeEmpty())
	})

	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		ginkgo.It("exits 6 with empty stdout on "+sig.String()+" during a wait", func() {
			arrived := make(chan struct{})
			var once sync.Once
			_, cleanup := diagnosticCLI(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/hello" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"schema": "haepari.envelope/v1", "operation": "hello", "ok": true,
						"data": client.Handshake{Protocol: "managed-execution/v1", Version: 1, InstallationID: "fixture", Capabilities: observing()},
					})
					return
				}
				once.Do(func() { close(arrived) })
				<-r.Context().Done()
			})
			defer cleanup()
			cmd := exec.Command(os.Args[0], "changes", "wait", "--after", changesTestEpoch+":1", "--timeout", "60s", "--json")
			cmd.Env = append(os.Environ(), "HAEPARI_TEST_CLI=1")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			gomega.Expect(cmd.Start()).To(gomega.Succeed())
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			finished := false
			defer func() {
				if !finished {
					_ = cmd.Process.Kill()
					<-done
				}
			}()
			gomega.Eventually(arrived, 10*time.Second).Should(gomega.BeClosed(), func() string { return stderr.String() })
			signalled := time.Now()
			gomega.Expect(cmd.Process.Signal(sig)).To(gomega.Succeed())
			var err error
			gomega.Eventually(done, 2*time.Second).Should(gomega.Receive(&err))
			finished = true
			gomega.Expect(time.Since(signalled)).To(gomega.BeNumerically("<", 2*time.Second))
			gomega.Expect(cmd.ProcessState.ExitCode()).To(gomega.Equal(6), stderr.String())
			gomega.Expect(stdout.String()).To(gomega.BeEmpty())
			gomega.Expect(stderr.String()).To(gomega.ContainSubstring(sig.String() + " signal received"))
		})
	}
})
