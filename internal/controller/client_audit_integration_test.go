//go:build integration

package controller

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/irootkernel/haepari/internal/managed"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// auditContextValue is a §4.2 maximum Aquarium-Context: 16 refs, 4,096 bytes.
func auditContextValue() string {
	ref := func(n int) string {
		return "aq:" + strings.Repeat("a", 32) + ":" + strings.Repeat("b", 32) + ":" + strings.Repeat("C", n-69)
	}
	refs := []string{ref(256)}
	for len(refs) < 16 {
		refs = append(refs, ref(255))
	}
	value := strings.Join(refs, ",")
	gomega.Expect(value).To(gomega.HaveLen(4096))
	return value
}

// auditMaxValues are the 11 §4.2 headers at their maximum valid lengths.
func auditMaxValues() map[string]string {
	return map[string]string{
		"Aquarium-Client":        "c" + strings.Repeat("c", 31) + "/V" + strings.Repeat("9", 63),
		"Aquarium-Actor":         "user",
		"Aquarium-Actor-Via":     strings.Repeat("v", 32),
		"Aquarium-Principal-Ref": strings.Repeat("p", 32) + ":" + strings.Repeat("P", 128),
		"Aquarium-Request-Id":    strings.Repeat("R", 64),
		"Aquarium-Origin":        "remote",
		"Aquarium-Shell-Origin":  "https://" + strings.Repeat("h", 253) + ":65535",
		"Aquarium-Auth-Strength": "step-up",
		"Aquarium-Step-Up-At":    "2026-12-11T00:00:00Z",
		"Aquarium-Passive-Read":  "1",
		"Aquarium-Context":       auditContextValue(),
	}
}

func auditHeaderPairs(values map[string]string) []string {
	var pairs []string
	for _, name := range clientAuditHeaders {
		if value, ok := values[name]; ok {
			pairs = append(pairs, name, value)
		}
	}
	return pairs
}

// auditFileLines returns the complete lines of one audit file; a missing file
// gives nil.
func auditFileLines(path string) []string {
	ginkgo.GinkgoHelper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(raw).To(gomega.HaveSuffix("\n"))
	return strings.SplitAfter(strings.TrimSuffix(string(raw), "\n"), "\n")
}

func auditLines(root string) []string {
	ginkgo.GinkgoHelper()
	return auditFileLines(filepath.Join(root, clientAuditFile))
}

func auditRecord(line string) map[string]any {
	ginkgo.GinkgoHelper()
	gomega.Expect(managed.ValidateUniqueJSONKeys([]byte(line))).To(gomega.Succeed())
	var record map[string]any
	gomega.Expect(json.Unmarshal([]byte(line), &record)).To(gomega.Succeed(), line)
	return record
}

// auditKeys returns the top-level keys of one line in order.
func auditKeys(line string) []string {
	ginkgo.GinkgoHelper()
	decoder := json.NewDecoder(strings.NewReader(line))
	_, err := decoder.Token()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	var keys []string
	for decoder.More() {
		token, err := decoder.Token()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		keys = append(keys, token.(string))
		var value json.RawMessage
		gomega.Expect(decoder.Decode(&value)).To(gomega.Succeed())
	}
	return keys
}

func auditRequest(base, method, path string, protocolHeaders bool, body string, headers ...string) (int, error) {
	request, err := http.NewRequest(method, base+path, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	if protocolHeaders {
		request.Header.Set("X-Haepari-Protocol", protocol)
		request.Header.Set("X-Haepari-Protocol-Min", "1")
		request.Header.Set("X-Haepari-Protocol-Max", "1")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Add(headers[i], headers[i+1])
	}
	response, err := (&http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(request)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func mustAudit(base, method, path string, headers ...string) int {
	ginkgo.GinkgoHelper()
	status, err := auditRequest(base, method, path, true, "", headers...)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return status
}

type failingFlushWriter struct {
	http.ResponseWriter
	err error
}

func (w failingFlushWriter) FlushError() error { return w.err }

var _ = ginkgo.Describe("Task050ClientAudit", ginkgo.Label("integration"), func() {
	ginkgo.It("records every header at its maximum in §4.2 order, within the PD-02 bounds (V78)", func() {
		f := newAttributionFixture()
		values := auditMaxValues()
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", auditHeaderPairs(values)...)).To(gomega.Equal(200))
		lines := auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(1))
		line := lines[0]
		gomega.Expect(len(line)).To(gomega.BeNumerically("<=", 1144))
		gomega.Expect(auditKeys(line)).To(gomega.Equal(append([]string{"schema", "at", "operation", "method", "status"}, clientAuditHeaders...)))
		record := auditRecord(line)
		gomega.Expect(record["schema"]).To(gomega.Equal(clientAuditSchema))
		gomega.Expect(record["at"]).To(gomega.MatchRegexp(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`))
		gomega.Expect([]any{record["operation"], record["method"], record["status"]}).To(gomega.Equal([]any{"resources.list", "GET", 200.0}))
		for name, value := range values {
			if name == "Aquarium-Context" {
				sum := sha256.Sum256([]byte(value))
				gomega.Expect(record[name]).To(gomega.Equal(map[string]any{"count": 16.0, "sha256": hex.EncodeToString(sum[:])}))
				gomega.Expect(line).NotTo(gomega.ContainSubstring("aq:"))
				continue
			}
			gomega.Expect(record[name]).To(gomega.Equal(value), name)
		}

		ginkgo.By("PD-02: Actor, Origin and Passive-Read invalid at the maximum of every other header")
		invalid := auditMaxValues()
		invalid["Aquarium-Actor"], invalid["Aquarium-Origin"], invalid["Aquarium-Passive-Read"] = "agent", "elsewhere", "2"
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", auditHeaderPairs(invalid)...)).To(gomega.Equal(200))
		lines = auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(2))
		gomega.Expect(len(lines[1])).To(gomega.BeNumerically("<=", 1154))
		record = auditRecord(lines[1])
		for _, name := range []string{"Aquarium-Actor", "Aquarium-Origin", "Aquarium-Passive-Read"} {
			gomega.Expect(record[name]).To(gomega.Equal("invalid"))
		}

		ginkgo.By("the bound itself: the longest operation, an invalid method and a three-digit status")
		fields := auditFields(http.Header{}, "invalid", "operator.projection")
		gomega.Expect(fields).To(gomega.BeEmpty())
		header := http.Header{}
		for name, value := range auditMaxValues() {
			header[name] = []string{value}
		}
		all := auditFields(header, http.MethodGet, "resources.list")
		bound := len(f.s.audit.line("operator.projection", "invalid", 503, all))
		header["Aquarium-Actor"], header["Aquarium-Origin"], header["Aquarium-Passive-Read"] = []string{"agent"}, []string{"elsewhere"}, []string{"2"}
		worst := len(f.s.audit.line("operator.projection", "invalid", 503, auditFields(header, http.MethodGet, "resources.list")))
		gomega.Expect([]int{bound, worst}).To(gomega.Equal([]int{1144, 1154}))
	})

	ginkgo.It("stores duplicated, grammar-invalid and context-rule-invalid values as invalid without changing the status", func() {
		f := newAttributionFixture()
		max := auditMaxValues()
		ginkgo.By("a duplicated header")
		pairs := append(auditHeaderPairs(max), "Aquarium-Client", max["Aquarium-Client"])
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", pairs...)).To(gomega.Equal(200))
		record := auditRecord(auditLines(f.root.Path)[0])
		gomega.Expect(record["Aquarium-Client"]).To(gomega.Equal("invalid"))
		gomega.Expect(record["Aquarium-Actor-Via"]).To(gomega.Equal(max["Aquarium-Actor-Via"]))
		gomega.Expect(record["Aquarium-Context"]).To(gomega.HaveKeyWithValue("count", 16.0))

		ginkgo.By("one grammar-invalid value per header")
		bad := map[string]string{
			"Aquarium-Client": "Bad/1", "Aquarium-Actor": "agent", "Aquarium-Actor-Via": "Via", "Aquarium-Principal-Ref": "p:short",
			"Aquarium-Request-Id": "short", "Aquarium-Origin": "elsewhere", "Aquarium-Shell-Origin": "ftp://host", "Aquarium-Auth-Strength": "weak",
			"Aquarium-Step-Up-At": "yesterday", "Aquarium-Passive-Read": "2", "Aquarium-Context": "aq:git:repo:a,,aq:git:repo:b",
		}
		for _, name := range clientAuditHeaders {
			before := len(auditLines(f.root.Path))
			gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", name, bad[name])).To(gomega.Equal(200), name)
			lines := auditLines(f.root.Path)
			gomega.Expect(lines).To(gomega.HaveLen(before + 1))
			record := auditRecord(lines[before])
			gomega.Expect(record[name]).To(gomega.Equal("invalid"), name)
			gomega.Expect(record["status"]).To(gomega.Equal(200.0))
		}
		context17 := strings.TrimSuffix(strings.Repeat("aq:git:repo:a,", 17), ",")
		mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Context", context17)
		lines := auditLines(f.root.Path)
		gomega.Expect(auditRecord(lines[len(lines)-1])["Aquarium-Context"]).To(gomega.Equal("invalid"))
		mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Context", "aq:git:repo:a, aq:git:repo:a")
		lines = auditLines(f.root.Path)
		gomega.Expect(auditRecord(lines[len(lines)-1])["Aquarium-Context"]).To(gomega.HaveKeyWithValue("count", 2.0))

		ginkgo.By("R050B-03 (a): Step-Up-At with Auth-Strength session")
		mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Auth-Strength", "session", "Aquarium-Step-Up-At", max["Aquarium-Step-Up-At"])
		lines = auditLines(f.root.Path)
		record = auditRecord(lines[len(lines)-1])
		gomega.Expect([]any{record["Aquarium-Auth-Strength"], record["Aquarium-Step-Up-At"]}).To(gomega.Equal([]any{"session", "invalid"}))
		mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Step-Up-At", max["Aquarium-Step-Up-At"])
		lines = auditLines(f.root.Path)
		gomega.Expect(auditRecord(lines[len(lines)-1])["Aquarium-Step-Up-At"]).To(gomega.Equal("invalid"))

		ginkgo.By("R050B-03 (b): Passive-Read outside a GET or HEAD manifest read")
		for _, c := range []struct{ method, path, operation string }{
			{"POST", "/v1/jobs", "submit"},
			{"GET", "/v1/jobs/bad!id/wait", "wait"},
			{"GET", "/aquarium/v1/describe", "describe"},
			{"GET", "/v1/hello", "hello"},
			{"HEAD", "/v1/resources", "resources.list"},
		} {
			body := ""
			if c.method == "POST" {
				body = "x"
			}
			_, err := auditRequest(f.server.URL, c.method, c.path, true, body, "Aquarium-Passive-Read", "1")
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			lines = auditLines(f.root.Path)
			record = auditRecord(lines[len(lines)-1])
			gomega.Expect(record["operation"]).To(gomega.Equal(c.operation))
			expected := "invalid"
			if c.method == "HEAD" {
				expected = "1"
			}
			gomega.Expect(record["Aquarium-Passive-Read"]).To(gomega.Equal(expected), c.path)
		}
	})

	ginkgo.It("labels an invalid method, a gate refusal, an unmatched route and a redirect, and leaves unaudited requests alone", func() {
		f := newAttributionFixture()
		path := filepath.Join(f.root.Path, clientAuditFile)
		ginkgo.By("no §4.2 header, an unknown Aquarium name or Idempotency-Key alone writes nothing")
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources")).To(gomega.Equal(200))
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Foo", "1")).To(gomega.Equal(200))
		gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", "Idempotency-Key", "key-1")).To(gomega.Equal(200))
		_, err := os.Lstat(path)
		gomega.Expect(os.IsNotExist(err)).To(gomega.BeTrue())

		ginkgo.By("R050A-04: a long custom method")
		method := strings.Repeat("M", 200)
		plain, err := auditRequest(f.server.URL, method, "/v1/resources", true, "")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		max := auditMaxValues()
		max["Aquarium-Actor"], max["Aquarium-Origin"], max["Aquarium-Passive-Read"] = "agent", "elsewhere", "1"
		audited, err := auditRequest(f.server.URL, method, "/v1/resources", true, "", auditHeaderPairs(max)...)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(audited).To(gomega.Equal(plain))
		gomega.Expect(plain).To(gomega.BeElementOf(404, 405))
		lines := auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(1))
		gomega.Expect(len(lines[0])).To(gomega.BeNumerically("<=", 1154))
		record := auditRecord(lines[0])
		gomega.Expect([]any{record["method"], record["status"], record["Aquarium-Passive-Read"]}).To(gomega.Equal([]any{"invalid", float64(plain), "invalid"}))

		ginkgo.By("a gate refusal keeps the route's id with status 400")
		status, err := auditRequest(f.server.URL, "GET", "/v1/resources", false, "", "Aquarium-Client", "gul/1.0")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(status).To(gomega.Equal(400))
		lines = auditLines(f.root.Path)
		record = auditRecord(lines[len(lines)-1])
		gomega.Expect([]any{record["operation"], record["status"]}).To(gomega.Equal([]any{"resources.list", 400.0}))

		ginkgo.By("unmatched routes and actions are unknown; accepted actions take their id")
		for path, operation := range map[string]string{
			"/v1/missing":                    "unknown",
			"/v1/resources/local-a/explode":  "unknown",
			"/v1/locks/grants/g/explode":     "unknown",
			"/v1/resources/local-a/pause":    "resource.pause",
			"/v1/locks/grants/grant/release": "lock.release",
			"/aquarium/v1/operations":        "operations",
		} {
			method := "POST"
			if strings.HasPrefix(path, "/aquarium/") || path == "/v1/missing" {
				method = "GET"
			}
			_, err := auditRequest(f.server.URL, method, path, true, "x", "Aquarium-Client", "gul/1.0")
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			lines = auditLines(f.root.Path)
			gomega.Expect(auditRecord(lines[len(lines)-1])["operation"]).To(gomega.Equal(operation), path)
		}

		ginkgo.By("N1: an uncleaned path is redirected and labelled with the route it cleans to")
		status, err = auditRequest(f.server.URL, "GET", "/v1//resources", true, "", "Aquarium-Client", "gul/1.0")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		lines = auditLines(f.root.Path)
		record = auditRecord(lines[len(lines)-1])
		gomega.Expect([]any{status, record["operation"], record["status"]}).To(gomega.Equal([]any{307, "resources.list", 307.0}))
	})

	ginkgo.It("logs a follow stream and a blocking read once at their status, and nothing for a disconnect (TE050-04)", func() {
		f := newAttributionFixture()
		job := f.submitAttributed("stream-job", "")
		ginkgo.By("a follow stream still flushes its first record while open")
		ctx, cancel := context.WithCancel(context.Background())
		request, err := http.NewRequestWithContext(ctx, "GET", f.server.URL+"/v1/jobs/"+job.JobID+"/events?follow=1", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		request.Header.Set("X-Haepari-Protocol", protocol)
		request.Header.Set("X-Haepari-Protocol-Min", "1")
		request.Header.Set("X-Haepari-Protocol-Max", "1")
		request.Header.Set("Aquarium-Client", "gul/1.0")
		response, err := http.DefaultClient.Do(request)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		first, err := bufio.NewReader(response.Body).ReadString('\n')
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(first).To(gomega.ContainSubstring(`"type":"page"`))
		lines := auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(1))
		record := auditRecord(lines[0])
		gomega.Expect([]any{record["operation"], record["status"]}).To(gomega.Equal([]any{"events", 200.0}))
		cancel()
		_ = response.Body.Close()

		ginkgo.By("a blocking changes.wait logs when its status is written")
		marker := task049Marker(task049Wait(f.server.URL, "after=none"))
		done := make(chan int, 1)
		go func() {
			defer ginkgo.GinkgoRecover()
			done <- mustAudit(f.server.URL, "GET", "/v1/changes/wait?after="+marker.String()+"&timeout=1s", "Aquarium-Passive-Read", "1")
		}()
		gomega.Consistently(func() []string { return auditLines(f.root.Path) }, 500*time.Millisecond, 50*time.Millisecond).Should(gomega.HaveLen(1))
		gomega.Eventually(done, 5*time.Second).Should(gomega.Receive(gomega.Equal(200)))
		lines = auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(2))
		record = auditRecord(lines[1])
		gomega.Expect([]any{record["operation"], record["status"], record["Aquarium-Passive-Read"]}).To(gomega.Equal([]any{"changes.wait", 200.0, "1"}))

		ginkgo.By("a client that disconnects before the status leaves no line")
		arrived := task049Arrival(f.s)
		ctx, cancel = context.WithCancel(context.Background())
		request, err = http.NewRequestWithContext(ctx, "GET", f.server.URL+"/v1/changes/wait?after="+marker.String()+"&timeout=25s", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		request.Header.Set("X-Haepari-Protocol", protocol)
		request.Header.Set("X-Haepari-Protocol-Min", "1")
		request.Header.Set("X-Haepari-Protocol-Max", "1")
		request.Header.Set("Aquarium-Client", "gul/1.0")
		failed := make(chan error, 1)
		go func() {
			response, err := http.DefaultClient.Do(request)
			if err == nil {
				_ = response.Body.Close()
			}
			failed <- err
		}()
		gomega.Eventually(arrived, 5*time.Second).Should(gomega.BeClosed())
		cancel()
		gomega.Eventually(failed, 5*time.Second).Should(gomega.Receive(gomega.HaveOccurred()))
		gomega.Consistently(func() []string { return auditLines(f.root.Path) }, time.Second, 50*time.Millisecond).Should(gomega.HaveLen(2))
	})

	ginkgo.It("passes an inner flush error through FlushError and keeps the inner writer reachable (R050A-03, R050B-01)", func() {
		sentinel := errors.New("inner flush failed")
		recorder := httptest.NewRecorder()
		inner := failingFlushWriter{ResponseWriter: recorder, err: sentinel}
		var statuses []int
		writer := &auditWriter{ResponseWriter: inner, emit: func(status int) { statuses = append(statuses, status) }}
		gomega.Expect(http.NewResponseController(writer).Flush()).To(gomega.MatchError(sentinel))
		gomega.Expect(writer.Unwrap()).To(gomega.Equal(http.ResponseWriter(inner)))
		writer.WriteHeader(http.StatusTeapot)
		_, err := writer.Write([]byte("x"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(statuses).To(gomega.Equal([]int{200}))

		informational := &auditWriter{ResponseWriter: httptest.NewRecorder(), emit: func(status int) { statuses = append(statuses, status) }}
		informational.WriteHeader(http.StatusEarlyHints)
		informational.WriteHeader(http.StatusAccepted)
		gomega.Expect(statuses).To(gomega.Equal([]int{200, 202}))
	})

	ginkgo.It("drops lines above the cap, rotates once per append and never loops (R050A-08)", func() {
		dir, err := os.MkdirTemp("/tmp", "hp-audit-")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		ginkgo.DeferCleanup(os.RemoveAll, dir)
		a := newClientAudit(dir)
		current, rotated := filepath.Join(dir, clientAuditFile), filepath.Join(dir, clientAuditRotated)
		a.append(bytes.Repeat([]byte("x"), clientAuditLineCap+1))
		gomega.Expect(a.dropped.Load()).To(gomega.Equal(int64(1)))
		_, err = os.Lstat(current)
		gomega.Expect(os.IsNotExist(err)).To(gomega.BeTrue())
		line := func(c byte) []byte { return append(bytes.Repeat([]byte{c}, 99), '\n') }
		a.limit = 250
		for _, c := range []byte("12") {
			a.append(line(c))
		}
		a.append(line('3'))
		gomega.Expect(os.ReadFile(rotated)).To(gomega.Equal(append(line('1'), line('2')...)))
		gomega.Expect(os.ReadFile(current)).To(gomega.Equal(line('3')))
		a.append(line('4'))
		a.append(line('5'))
		gomega.Expect(os.ReadFile(rotated)).To(gomega.Equal(append(line('3'), line('4')...)))
		gomega.Expect(os.ReadFile(current)).To(gomega.Equal(line('5')))
		gomega.Expect(a.dropped.Load()).To(gomega.Equal(int64(1)))
		a.limit = 50
		a.append(line('6'))
		gomega.Expect(os.ReadFile(rotated)).To(gomega.Equal(line('5')))
		gomega.Expect(os.ReadFile(current)).To(gomega.BeEmpty())
		a.append(line('7'))
		gomega.Expect(os.ReadFile(rotated)).To(gomega.Equal(line('5')))
		gomega.Expect(os.ReadFile(current)).To(gomega.BeEmpty())
		gomega.Expect(a.dropped.Load()).To(gomega.Equal(int64(3)))
		for _, name := range []string{current, rotated} {
			info, err := os.Stat(name)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(info.Mode().Perm()).To(gomega.Equal(os.FileMode(0600)))
		}
	})

	ginkgo.It("refuses a symlink, a hard link, a directory, a 0644 file and a FIFO without blocking the request (R050A-01)", func() {
		f := newAttributionFixture()
		path := filepath.Join(f.root.Path, clientAuditFile)
		outside := filepath.Join(filepath.Dir(f.root.Path), "outside")
		gomega.Expect(os.WriteFile(outside, []byte("outside\n"), 0600)).To(gomega.Succeed())
		cases := []struct {
			name    string
			prepare func()
			check   func()
		}{
			{"symlink", func() { gomega.Expect(os.Symlink(outside, path)).To(gomega.Succeed()) }, func() {
				gomega.Expect(os.ReadFile(outside)).To(gomega.Equal([]byte("outside\n")))
			}},
			{"hard link", func() { gomega.Expect(os.Link(outside, path)).To(gomega.Succeed()) }, func() {
				gomega.Expect(os.ReadFile(path)).To(gomega.Equal([]byte("outside\n")))
			}},
			{"directory", func() { gomega.Expect(os.Mkdir(path, 0700)).To(gomega.Succeed()) }, func() {
				entries, err := os.ReadDir(path)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(entries).To(gomega.BeEmpty())
			}},
			{"mode 0644", func() {
				gomega.Expect(os.WriteFile(path, []byte("public\n"), 0600)).To(gomega.Succeed())
				gomega.Expect(os.Chmod(path, 0644)).To(gomega.Succeed())
			}, func() {
				gomega.Expect(os.ReadFile(path)).To(gomega.Equal([]byte("public\n")))
			}},
			{"fifo", func() { gomega.Expect(syscall.Mkfifo(path, 0600)).To(gomega.Succeed()) }, func() {
				info, err := os.Lstat(path)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(info.Mode() & os.ModeNamedPipe).NotTo(gomega.BeZero())
			}},
		}
		for _, c := range cases {
			ginkgo.By(c.name)
			c.prepare()
			before := f.s.audit.dropped.Load()
			start := time.Now()
			gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/resources", "Aquarium-Client", "gul/1.0")).To(gomega.Equal(200), c.name)
			gomega.Expect(time.Since(start)).To(gomega.BeNumerically("<", 5*time.Second), c.name)
			gomega.Expect(f.s.audit.dropped.Load()).To(gomega.Equal(before+1), c.name)
			c.check()
			gomega.Expect(os.RemoveAll(path)).To(gomega.Succeed())
		}
	})

	ginkgo.It("writes 32 concurrent audited requests as 32 whole lines", func() {
		f := newAttributionFixture()
		var group sync.WaitGroup
		for i := range 32 {
			group.Add(1)
			go func() {
				defer group.Done()
				defer ginkgo.GinkgoRecover()
				id := strings.Repeat("r", 15) + string(rune('A'+i%26)) + strings.Repeat("0", i/26+1)
				gomega.Expect(mustAudit(f.server.URL, "GET", "/v1/locks", "Aquarium-Request-Id", id, "Aquarium-Context", auditContextValue())).To(gomega.Equal(200))
			}()
		}
		group.Wait()
		lines := auditLines(f.root.Path)
		gomega.Expect(lines).To(gomega.HaveLen(32))
		ids := map[any]bool{}
		for _, line := range lines {
			record := auditRecord(line)
			gomega.Expect(record["operation"]).To(gomega.Equal("locks.list"))
			ids[record["Aquarium-Request-Id"]] = true
		}
		gomega.Expect(ids).To(gomega.HaveLen(32))
		gomega.Expect(f.s.audit.dropped.Load()).To(gomega.BeZero())
	})

	ginkgo.It("leaves both audit files byte-identical across a Job purge", func() {
		db, s, r, job, object := cancellationRuntime(ginkgo.GinkgoT(), "mkdir -p ../results; printf retained > ../results/output.txt")
		defer db.Close()
		gomega.Expect(s.executeLocal(r, job, object, time.Now().Add(5*time.Second))).To(gomega.Succeed())
		server := httptest.NewServer(s.routes())
		defer server.Close()
		s.audit.limit = 600
		for range 3 {
			gomega.Expect(mustAudit(server.URL, "GET", "/v1/jobs/"+r.JobID, "Aquarium-Client", "gul/1.0", "Aquarium-Request-Id", strings.Repeat("q", 64))).To(gomega.Equal(200))
		}
		files := []string{filepath.Join(s.root.Path, clientAuditFile), filepath.Join(s.root.Path, clientAuditRotated)}
		before := map[string][]byte{}
		for _, name := range files {
			raw, err := os.ReadFile(name)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(raw).NotTo(gomega.BeEmpty())
			before[name] = raw
		}
		finished, err := s.ledger.Snapshot(r.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		purged, err := s.purgeJob(r.JobID, finished.JobRevision)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(purged.Complete).To(gomega.BeTrue())
		for _, name := range files {
			gomega.Expect(os.ReadFile(name)).To(gomega.Equal(before[name]), name)
		}
	})
})
