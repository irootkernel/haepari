package main

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// observerController answers hello with fixed capabilities and every read
// with an empty page, recording each non-hello request target.
type observerController struct {
	capabilities []string
	mu           sync.Mutex
	targets      []string
	hellos       int
}

func (f *observerController) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(op string, data any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"schema": "haepari.envelope/v1", "operation": op, "ok": true, "data": data})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/v1/hello" {
		f.hellos++
		reply("hello", client.Handshake{Protocol: "managed-execution/v1", Version: 1, InstallationID: "fixture", Capabilities: f.capabilities})
		return
	}
	f.targets = append(f.targets, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	switch {
	case r.URL.Path == "/v1/jobs":
		reply("jobs.list", map[string]any{"jobs": []any{}, "more": false})
	case r.URL.Path == "/v1/locks":
		reply("locks.list", map[string]any{"installation_id": "fixture", "now": "2026-12-01T00:00:00Z", "requests": []any{}})
	default:
		reply("inspect", map[string]any{"receipt": map[string]any{"job_id": "job-1"}})
	}
}

func (f *observerController) seen() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hellos, append([]string{}, f.targets...)
}

// refuseObserverReads runs every opt-in against a controller that lacks
// observer-reads/v1 and expects the shared refusal after hello only.
func refuseObserverReads(capabilities []string) {
	fake := &observerController{capabilities: capabilities}
	_, cleanup := diagnosticCLI(fake.ServeHTTP)
	defer cleanup()
	for _, args := range [][]string{
		{"jobs", "list", "--active", "--json"},
		{"jobs", "list", "--attribution", "--json"},
		{"inspect", "job-1", "--attribution", "--json"},
		{"inspect", "job-1", "--json", "--attribution"},
		{"locks", "list", "--active", "--json"},
		{"locks", "list", "--attribution", "--json"},
	} {
		code, stdout, stderr := runRefsCLI(args...)
		gomega.Expect([]any{code, stdout, stderr}).To(gomega.Equal([]any{2, "", "UNSUPPORTED: The selected controller did not advertise observer-reads/v1.\n"}), "%d capabilities %q", len(capabilities), args)
	}
	hellos, targets := fake.seen()
	gomega.Expect(hellos).To(gomega.Equal(6))
	gomega.Expect(targets).To(gomega.BeEmpty())
}

var observerCapabilities = append(append([]string{}, v011Capabilities...), managed.ContextRefsCapability, managed.ObserverReadsCapability)

var _ = ginkgo.Describe("Task048CLIObserverReads", ginkgo.Label("unit"), func() {
	ginkgo.It("rejects invalid combinations and inspect arguments before connecting", func() {
		fake := &observerController{capabilities: observerCapabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		code, stdout, stderr := runRefsCLI("jobs", "list", "--active", "--state", "queued", "--json")
		gomega.Expect([]any{code, stdout, stderr}).To(gomega.Equal([]any{2, "", "--active excludes --state\n"}))
		for _, args := range [][]string{
			{"inspect", "", "--json"}, {"inspect", "--json", "job-1"}, {"inspect", "-job", "--json"}, {"inspect", "--attribution", "--json"},
			{"inspect", "job-1"}, {"inspect", "job-1", "--attribution"}, {"inspect", "job-1", "--json", "--json"},
			{"inspect", "job-1", "--attribution", "--attribution", "--json"}, {"inspect", "job-1", "--json", "--attribution", "--extra"},
			{"inspect", "job-1", "--json=true"}, {"inspect", "job-1", "--json", "extra"},
		} {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect([]any{code, stdout, stderr}).To(gomega.Equal([]any{2, "", "usage: haepari inspect <job-id> --json\n"}), "%q", args)
		}
		for _, args := range [][]string{{"resources", "list", "--active", "--json"}, {"resources", "list", "--attribution", "--json"}, {"locks", "list", "--active=2", "--json"}} {
			code, stdout, _ := runRefsCLI(args...)
			gomega.Expect([]any{code, stdout}).To(gomega.Equal([]any{2, ""}), "%q", args)
		}
		hellos, targets := fake.seen()
		gomega.Expect(hellos).To(gomega.BeZero())
		gomega.Expect(targets).To(gomega.BeEmpty())
	})

	ginkgo.It("sends the literal opt-ins and keeps legacy requests unchanged", func() {
		fake := &observerController{capabilities: observerCapabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		for _, args := range [][]string{
			{"jobs", "list", "--json"},
			{"jobs", "list", "--active", "--attribution", "--resource", "local-a", "--json"},
			{"jobs", "list", "--active", "--state=", "--json"},
			{"inspect", "job-1", "--json"},
			{"inspect", "job-1", "--attribution", "--json"},
			{"inspect", "job-1", "--json", "--attribution"},
			{"locks", "list", "--json"},
			{"locks", "list", "--active", "--lock", "review", "--json"},
			{"locks", "list", "--attribution", "--limit", "7", "--json"},
		} {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect(code).To(gomega.BeZero(), "%q: %s", args, stderr)
			gomega.Expect(stdout).NotTo(gomega.BeEmpty(), "%q", args)
		}
		_, targets := fake.seen()
		gomega.Expect(targets).To(gomega.Equal([]string{
			"GET /v1/jobs?cursor=&limit=50&resource=&state=",
			"GET /v1/jobs?active=1&attribution=1&cursor=&limit=50&resource=local-a&state=",
			"GET /v1/jobs?active=1&cursor=&limit=50&resource=&state=",
			"GET /v1/jobs/job-1?",
			"GET /v1/jobs/job-1?attribution=1",
			"GET /v1/jobs/job-1?attribution=1",
			"GET /v1/locks?limit=50",
			"GET /v1/locks?active=1&limit=50&lock=review",
			"GET /v1/locks?attribution=1&limit=7",
		}))
	})

	ginkgo.It("refuses opt-ins after hello when observer-reads/v1 is missing and sends nothing else", func() {
		for _, capabilities := range [][]string{v011Capabilities, append(append([]string{}, v011Capabilities...), managed.ContextRefsCapability)} {
			refuseObserverReads(capabilities)
		}
	})

	ginkgo.It("keeps the advisory-lock refusal byte-identical when locks are not advertised", func() {
		fake := &observerController{capabilities: []string{"managed-execution/v1", managed.ObserverReadsCapability}}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		legacyCode, legacyStdout, legacyStderr := runRefsCLI("locks", "list", "--json")
		gomega.Expect(legacyCode).NotTo(gomega.BeZero())
		for _, args := range [][]string{{"locks", "list", "--active", "--json"}, {"locks", "list", "--attribution", "--json"}} {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect([]any{code, stdout, stderr}).To(gomega.Equal([]any{legacyCode, legacyStdout, legacyStderr}), "%q", args)
		}
		_, targets := fake.seen()
		gomega.Expect(targets).To(gomega.BeEmpty())
	})
})
