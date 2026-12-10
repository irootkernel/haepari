package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/state"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// v011Capabilities is the hello list of a v0.1.1 controller.
var v011Capabilities = []string{"managed-execution/v1", "durable-observation/v1", "advisory-lock/v1", "managed-recovery/v1", "artifact-delivery/v1", "evidence-retention/v1", "job-evidence-recovery/v1", "persistent-guest-identity/v1"}

const fullDeadlineSpec = `{"mode":"auto","deadlines":{"queue_seconds":1,"prepare_seconds":1,"run_seconds":1,"collect_seconds":1,"cleanup_seconds":1}}`
const partialDeadlineSpec = `{"mode":"auto","deadlines":{"queue_seconds":1,"run_seconds":1,"collect_seconds":1,"cleanup_seconds":1}}`

func lookupValue(value string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if name != "AQUARIUM_CONTEXT" {
			return "", false
		}
		return value, true
	}
}

func unsetLookup(string) (string, bool) { return "", false }

// ambientOfLength pads a valid value with an unknown key to exactly n bytes.
func ambientOfLength(n int) string {
	prefix := `{"v":1,"refs":["aq:git:repo:abc"],"pad":"`
	return prefix + strings.Repeat("x", n-len(prefix)-2) + `"}`
}

// refsController closed-decodes create bodies with the fields its hello
// implies, as an older controller does, and records every request.
type refsController struct {
	capabilities []string
	failConfig   bool
	mu           sync.Mutex
	posts        []string
	configGets   int
}

func (f *refsController) envelope(w http.ResponseWriter, status int, op string, data any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"schema": "haepari.envelope/v1", "operation": op, "ok": true, "data": data})
}

func (f *refsController) refuse(w http.ResponseWriter, op string) {
	w.WriteHeader(400)
	_ = json.NewEncoder(w).Encode(map[string]any{"schema": "haepari.envelope/v1", "operation": op, "ok": false, "error": map[string]string{"code": "INVALID_REQUEST", "message": "The request is malformed or unsafe.", "retry": "none"}})
}

func (f *refsController) closed(raw []byte, target any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil
}

func (f *refsController) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	attribution := false
	for _, name := range f.capabilities {
		attribution = attribution || name == managed.ContextRefsCapability
	}
	switch {
	case r.URL.Path == "/v1/hello":
		f.envelope(w, 200, "hello", map[string]any{"protocol": "managed-execution/v1", "protocol_version": 1, "installation_id": "fixture", "capabilities": f.capabilities})
	case r.URL.Path == "/v1/operator/projection":
		f.mu.Lock()
		f.configGets++
		f.mu.Unlock()
		w.WriteHeader(503)
		_ = json.NewEncoder(w).Encode(map[string]any{"schema": "haepari.envelope/v1", "operation": "operator.projection", "ok": false, "error": map[string]string{"code": "STORAGE_UNAVAILABLE", "message": "Fixture configuration is unavailable.", "retry": "none"}})
	case r.Method == "POST":
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.posts = append(f.posts, r.URL.Path+" "+string(raw))
		f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/jobs":
			var v011 struct {
				Spec       json.RawMessage `json:"spec"`
				RequestKey string          `json:"request_key"`
			}
			var v012 struct {
				Spec        json.RawMessage `json:"spec"`
				RequestKey  string          `json:"request_key"`
				ContextRefs []string        `json:"context_refs"`
			}
			if (attribution && !f.closed(raw, &v012)) || (!attribution && !f.closed(raw, &v011)) {
				f.refuse(w, "submit")
				return
			}
			f.envelope(w, 200, "submit", managed.Receipt{JobID: "job-1", JobRevision: 1, JobState: "queued", ResourceID: "local-a"})
		case "/v1/locks/acquire":
			var v011 managed.LockAcquireRequest
			var v012 struct {
				managed.LockAcquireRequest
				ContextRefs []string `json:"context_refs"`
			}
			if (attribution && !f.closed(raw, &v012)) || (!attribution && !f.closed(raw, &v011)) {
				f.refuse(w, "lock.acquire")
				return
			}
			f.envelope(w, 200, "lock.acquire", managed.LockReply{Receipt: managed.LockReceipt{Operation: "acquire", RequestID: "00000000000000000000000000000001", State: "queued"}, Current: managed.LockRequest{InstallationID: "fixture", LockID: "review", RequestID: "00000000000000000000000000000001", RequestKey: "k", Holder: "h", State: "queued", Slot: -1}})
		default:
			f.refuse(w, "unexpected")
		}
	case strings.HasSuffix(r.URL.Path, "/wait"):
		f.envelope(w, 200, "wait", managed.Result{Schema: "haepari.result/v1", JobID: "job-1", ResourceID: "local-a", JobState: "finished", FinalVerdict: managed.Pass})
	default:
		f.refuse(w, "unexpected")
	}
}

func (f *refsController) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts)
}

func (f *refsController) lastPost() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	gomega.Expect(f.posts).NotTo(gomega.BeEmpty())
	return f.posts[len(f.posts)-1]
}

func refsSpecFile(content string) string {
	path := filepath.Join(ginkgo.GinkgoT().TempDir(), "job.json")
	gomega.Expect(os.WriteFile(path, []byte(content), 0600)).To(gomega.Succeed())
	return path
}

func runRefsCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func refsCommands(spec string, extra ...string) map[string][]string {
	with := func(args ...string) []string { return append(args, extra...) }
	return map[string][]string{
		"submit --json": with("submit", "--spec", spec, "--request-key", "k", "--json"),
		"run":           with("run", "--spec", spec, "--request-key", "k"),
		"run --json":    with("run", "--spec", spec, "--request-key", "k", "--json"),
		"lock acquire":  with("lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json"),
	}
}

var _ = ginkgo.Describe("ContextRefsCLIFunctions", ginkgo.Label("unit"), func() {
	ginkgo.It("checks explicit refs by count and grammar without echoing values", func() {
		var sixteen []string
		for i := 0; i < 16; i++ {
			sixteen = append(sixteen, fmt.Sprintf("aq:git:repo:r%d", i))
		}
		refs, err := explicitContextRefs(sixteen)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.Equal(sixteen))
		_, err = explicitContextRefs(append([]string{"aq:git:repo:r0"}, sixteen...))
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("at most 16")))
		_, err = explicitContextRefs([]string{"aq:git:repo:a", "aq:git:repo:b", "/Users/secret/.git"})
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("--context-ref 3 ")))
		gomega.Expect(err.Error()).NotTo(gomega.ContainSubstring("secret"))
		refs, err = explicitContextRefs([]string{"aq:git:repo:b", "aq:git:repo:a", "aq:git:repo:b"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.Equal([]string{"aq:git:repo:b", "aq:git:repo:a"}))
		refs, err = explicitContextRefs(nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.BeNil())
	})

	ginkgo.It("applies the whole-value ambient rules", func() {
		gomega.Expect(readAmbientContext(unsetLookup)).To(gomega.Equal(ambientContext{}))
		gomega.Expect(ambientOfLength(4095)).To(gomega.HaveLen(4095))
		for _, n := range []int{4095, 4096} {
			gomega.Expect(readAmbientContext(lookupValue(ambientOfLength(n)))).To(gomega.Equal(ambientContext{refs: []string{"aq:git:repo:abc"}}), fmt.Sprint(n))
		}
		gomega.Expect(readAmbientContext(lookupValue(ambientOfLength(4097))).ignored).To(gomega.Equal("over 4096 bytes"))
		spaced := " \n\t" + `{"v":1,"refs":["aq:git:repo:abc"]}` + "\r\n "
		gomega.Expect(readAmbientContext(lookupValue(spaced))).To(gomega.Equal(ambientContext{refs: []string{"aq:git:repo:abc"}}))
		gomega.Expect(readAmbientContext(lookupValue(strings.Repeat(" ", 4096-len(`{"v":1,"refs":[]}`)) + `{"v":1,"refs":[]}`))).To(gomega.Equal(ambientContext{}))
		gomega.Expect(readAmbientContext(lookupValue(strings.Repeat(" ", 4097-len(`{"v":1,"refs":[]}`)) + `{"v":1,"refs":[]}`)).ignored).To(gomega.Equal("over 4096 bytes"))
		for value, reason := range map[string]string{
			"":                                     "empty value",
			"{\"v\":1,\"refs\":[\"\xff\"]}":        "invalid UTF-8",
			`not json`:                             "invalid JSON",
			`{"v":1,"refs":[]} {}`:                 "invalid JSON",
			`{"v":1,"refs":[]}x`:                   "invalid JSON",
			`{"v":1,"v":1,"refs":[]}`:              "invalid JSON",
			`{"v":1,"refs":[],"refs":[]}`:          "invalid JSON",
			`null`:                                 "not a JSON object",
			`[{"v":1,"refs":[]}]`:                  "not a JSON object",
			`"text"`:                               "not a JSON object",
			`{"refs":["aq:git:repo:a"]}`:           "v is not 1",
			`{"v":0,"refs":["aq:git:repo:a"]}`:     "v is not 1",
			`{"v":2,"refs":["aq:git:repo:a"]}`:     "v is not 1",
			`{"v":"1","refs":["aq:git:repo:a"]}`:   "v is not 1",
			`{"v":1.0,"refs":["aq:git:repo:a"]}`:   "v is not 1",
			`{"v":true,"refs":["aq:git:repo:a"]}`:  "v is not 1",
			`{"V":1,"refs":["aq:git:repo:a"]}`:     "v is not 1",
			`{"v":1,"REFS":["aq:git:repo:a"]}`:     "refs is not an array",
			`{"v":1}`:                              "refs is not an array",
			`{"v":1,"refs":null}`:                  "refs is not an array",
			`{"v":1,"refs":{"a":"aq:git:repo:a"}}`: "refs is not an array",
			`{"v":1,"refs":"aq:git:repo:a"}`:       "refs is not an array",
		} {
			got := readAmbientContext(lookupValue(value))
			gomega.Expect(got).To(gomega.Equal(ambientContext{ignored: reason}), fmt.Sprintf("%q", value))
		}
	})

	ginkgo.It("drops bad elements individually and keeps unknown keys silent", func() {
		long := "aq:git:repo:" + strings.Repeat("a", 250)
		got := readAmbientContext(lookupValue(`{"v":1,"note":"kept silently","refs":["aq:git:repo:a",1,null,"bad",{"x":1},["aq:git:repo:c"],"` + long + `","aq:git:repo:b","aq:git:repo:a"]}`))
		gomega.Expect(got).To(gomega.Equal(ambientContext{refs: []string{"aq:git:repo:a", "aq:git:repo:b", "aq:git:repo:a"}, invalid: 6}))
		gomega.Expect(readAmbientContext(lookupValue(`{"v":1,"refs":[]}`))).To(gomega.Equal(ambientContext{}))
	})

	ginkgo.It("merges explicit refs first and counts each unique overflow once", func() {
		merged, overflow := mergeContextRefs([]string{"aq:git:repo:b", "aq:git:repo:a"}, []string{"aq:git:repo:a", "aq:git:repo:c", "aq:git:repo:c"})
		gomega.Expect(merged).To(gomega.Equal([]string{"aq:git:repo:b", "aq:git:repo:a", "aq:git:repo:c"}))
		gomega.Expect(overflow).To(gomega.BeZero())
		var explicit []string
		for i := 0; i < 15; i++ {
			explicit = append(explicit, fmt.Sprintf("aq:git:repo:e%d", i))
		}
		merged, overflow = mergeContextRefs(explicit, []string{"aq:git:repo:e0", "aq:git:repo:x", "aq:git:repo:y", "aq:git:repo:z", "aq:git:repo:y", "aq:git:repo:x"})
		gomega.Expect(merged).To(gomega.HaveLen(16))
		gomega.Expect(merged[15]).To(gomega.Equal("aq:git:repo:x"))
		gomega.Expect(overflow).To(gomega.Equal(2))
		gomega.Expect(ambientDiagnostic(ambientContext{invalid: 1}, 2, true)).To(gomega.Equal("haepari: AQUARIUM_CONTEXT: 1 invalid ref dropped; 2 refs beyond 16 dropped; refs not sent: controller lacks attribution/v1"))
		gomega.Expect(ambientDiagnostic(ambientContext{ignored: "over 4096 bytes"}, 0, false)).To(gomega.Equal("haepari: AQUARIUM_CONTEXT ignored (over 4096 bytes)"))
		gomega.Expect(ambientDiagnostic(ambientContext{}, 0, false)).To(gomega.BeEmpty())
	})

	ginkgo.It("names AQUARIUM_CONTEXT only in the CLI reader", func() {
		var holders []string
		gomega.Expect(filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "node_modules" || entry.Name() == ".codegraph") {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if bytes.Contains(raw, []byte("AQUARIUM_CONTEXT")) {
				holders = append(holders, filepath.ToSlash(path))
			}
			return nil
		})).To(gomega.Succeed())
		gomega.Expect(holders).To(gomega.Equal([]string{"../../cmd/haepari/context_refs.go"}))
	})
})

var _ = ginkgo.Describe("ContextRefsCLIOldController", ginkgo.Label("unit"), func() {
	ginkgo.It("refuses explicit refs after hello with the shared message and sends nothing", func() {
		fake := &refsController{capabilities: v011Capabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		spec := refsSpecFile(partialDeadlineSpec)
		for name, args := range refsCommands(spec, "--context-ref", "aq:git:repo:abc") {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect(code).To(gomega.Equal(2), name)
			gomega.Expect(stdout).To(gomega.BeEmpty(), name)
			gomega.Expect(stderr).To(gomega.Equal("UNSUPPORTED: The selected controller did not advertise attribution/v1.\n"), name)
		}
		gomega.Expect(fake.postCount()).To(gomega.BeZero())
		gomega.Expect(fake.configGets).To(gomega.BeZero())
	})

	ginkgo.It("omits ambient refs with one line and leaves the request unchanged", func() {
		fake := &refsController{capabilities: v011Capabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":["aq:git:repo:abc"]}`)
		spec := refsSpecFile(fullDeadlineSpec)
		for name, args := range refsCommands(spec) {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect(code).To(gomega.Equal(0), name+": "+stderr)
			gomega.Expect(stderr).To(gomega.Equal("haepari: AQUARIUM_CONTEXT: refs not sent: controller lacks attribution/v1\n"), name)
			gomega.Expect(fake.lastPost()).NotTo(gomega.ContainSubstring("context_refs"), name)
			lines := strings.Split(strings.TrimSpace(stdout), "\n")
			var envelope map[string]any
			gomega.Expect(json.Unmarshal([]byte(lines[len(lines)-1]), &envelope)).To(gomega.Succeed(), name)
		}
	})

	ginkgo.It("writes nothing for an empty ambient list and no refs-not-sent clause for invalid refs only", func() {
		fake := &refsController{capabilities: v011Capabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		spec := refsSpecFile(fullDeadlineSpec)
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":[]}`)
		code, _, stderr := runRefsCLI("submit", "--spec", spec, "--request-key", "k", "--json")
		gomega.Expect(code).To(gomega.Equal(0))
		gomega.Expect(stderr).To(gomega.BeEmpty())
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":["bad",7]}`)
		code, _, stderr = runRefsCLI("submit", "--spec", spec, "--request-key", "k", "--json")
		gomega.Expect(code).To(gomega.Equal(0))
		gomega.Expect(stderr).To(gomega.Equal("haepari: AQUARIUM_CONTEXT: 2 invalid refs dropped\n"))
	})

	ginkgo.It("sends v0.1.1 bodies byte for byte without refs or a variable", func() {
		fake := &refsController{capabilities: v011Capabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		spec := refsSpecFile(fullDeadlineSpec)
		code, _, stderr := runRefsCLI("submit", "--spec", spec, "--request-key", "k", "--json")
		gomega.Expect(code).To(gomega.Equal(0))
		gomega.Expect(stderr).To(gomega.BeEmpty())
		gomega.Expect(fake.lastPost()).To(gomega.Equal(`/v1/jobs {"request_key":"k","spec":` + fullDeadlineSpec + `}`))
		code, _, stderr = runRefsCLI("lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json")
		gomega.Expect(code).To(gomega.Equal(0))
		gomega.Expect(stderr).To(gomega.BeEmpty())
		gomega.Expect(fake.lastPost()).To(gomega.Equal(`/v1/locks/acquire {"lock_id":"review","request_key":"k","holder":"h"}`))
	})

	ginkgo.It("writes no ambient line when the invocation ends before the create request", func() {
		fake := &refsController{capabilities: v011Capabilities}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `not json`)
		code, stdout, stderr := runRefsCLI("submit", "--spec", refsSpecFile(partialDeadlineSpec), "--request-key", "k", "--json")
		gomega.Expect(code).To(gomega.Equal(2))
		gomega.Expect(stdout).To(gomega.BeEmpty())
		gomega.Expect(stderr).To(gomega.ContainSubstring("accepted configuration projection is unavailable"))
		gomega.Expect(stderr).NotTo(gomega.ContainSubstring("AQUARIUM_CONTEXT"))
		gomega.Expect(strings.Count(stderr, "\n")).To(gomega.Equal(1))
		gomega.Expect(fake.configGets).To(gomega.Equal(1))
		gomega.Expect(fake.postCount()).To(gomega.BeZero())
	})

	ginkgo.It("keeps the advisory-lock refusal byte for byte when refs are present", func() {
		fake := &refsController{capabilities: []string{"managed-execution/v1"}}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		code, stdout, stderr := runRefsCLI("lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json")
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `not json`)
		refCode, refStdout, refStderr := runRefsCLI("lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json", "--context-ref", "aq:git:repo:abc")
		gomega.Expect(code).To(gomega.Equal(2))
		gomega.Expect([]any{refCode, refStdout, refStderr}).To(gomega.Equal([]any{code, stdout, stderr}))
		gomega.Expect(fake.postCount()).To(gomega.BeZero())
	})

	ginkgo.It("rejects --context-ref on other lock actions", func() {
		for _, action := range []string{"wait", "renew", "release", "cancel", "keepalive"} {
			code, _, stderr := runRefsCLI("lock", action, "00000000000000000000000000000001", "--json", "--context-ref", "aq:git:repo:abc")
			gomega.Expect(code).To(gomega.Equal(2), action)
			gomega.Expect(stderr).To(gomega.ContainSubstring("context-ref"), action)
		}
	})
})

var _ = ginkgo.Describe("ContextRefsCLINewController", ginkgo.Label("unit"), func() {
	ginkgo.It("sends explicit refs first, then ambient refs, and reports overflow once", func() {
		fake := &refsController{capabilities: append(append([]string{}, v011Capabilities...), managed.ContextRefsCapability)}
		_, cleanup := diagnosticCLI(fake.ServeHTTP)
		defer cleanup()
		spec := refsSpecFile(fullDeadlineSpec)
		ginkgo.GinkgoT().Setenv("AQUARIUM_CONTEXT", `{"v":1,"refs":["aq:git:repo:a","aq:git:repo:c"]}`)
		code, _, stderr := runRefsCLI("submit", "--spec", spec, "--request-key", "k", "--json", "--context-ref", "aq:git:repo:b", "--context-ref", "aq:git:repo:a", "--context-ref", "aq:git:repo:b")
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		gomega.Expect(stderr).To(gomega.BeEmpty())
		gomega.Expect(fake.lastPost()).To(gomega.Equal(`/v1/jobs {"context_refs":["aq:git:repo:b","aq:git:repo:a","aq:git:repo:c"],"request_key":"k","spec":` + fullDeadlineSpec + `}`))
		args := []string{"lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json"}
		for i := 0; i < 16; i++ {
			args = append(args, "--context-ref", fmt.Sprintf("aq:git:repo:e%d", i))
		}
		code, _, stderr = runRefsCLI(args...)
		gomega.Expect(code).To(gomega.Equal(0), stderr)
		gomega.Expect(stderr).To(gomega.Equal("haepari: AQUARIUM_CONTEXT: 2 refs beyond 16 dropped\n"))
		gomega.Expect(fake.lastPost()).To(gomega.ContainSubstring(`"aq:git:repo:e15"]}`))
	})
})

var _ = ginkgo.Describe("ContextRefsCLIUsage", ginkgo.Label("unit"), func() {
	ginkgo.It("reports ref usage errors before connecting", func() {
		root, err := state.Resolve(filepath.Join(ginkgo.GinkgoT().TempDir(), "state"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(root.Prepare()).To(gomega.Succeed())
		ginkgo.GinkgoT().Setenv("HAEPARI_HOME", root.Path)
		spec := refsSpecFile(fullDeadlineSpec)
		var seventeen []string
		for i := 0; i < 17; i++ {
			seventeen = append(seventeen, "--context-ref", fmt.Sprintf("aq:git:repo:r%d", i))
		}
		for name, args := range map[string][]string{
			"submit seventeen": append([]string{"submit", "--spec", spec, "--request-key", "k", "--json"}, seventeen...),
			"submit invalid":   {"submit", "--spec", spec, "--request-key", "k", "--json", "--context-ref", "/Users/x/.git"},
			"run invalid":      {"run", "--spec", spec, "--request-key", "k", "--context-ref", "aq:Git:repo:x"},
			"lock seventeen":   append([]string{"lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json"}, seventeen...),
			"lock invalid":     {"lock", "acquire", "review", "--request-key", "k", "--holder", "h", "--json", "--context-ref", ""},
		} {
			code, stdout, stderr := runRefsCLI(args...)
			gomega.Expect(code).To(gomega.Equal(2), name)
			gomega.Expect(stdout).To(gomega.BeEmpty(), name)
			gomega.Expect(stderr).To(gomega.ContainSubstring("--context-ref"), name)
			gomega.Expect(stderr).NotTo(gomega.ContainSubstring("cannot connect"), name)
			gomega.Expect(stderr).NotTo(gomega.ContainSubstring("/Users/x"), name)
		}
	})
})
