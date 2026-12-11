//go:build integration

package controller

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/irootkernel/haepari/internal/client"
	"github.com/irootkernel/haepari/internal/managed"
	"github.com/irootkernel/haepari/internal/platform"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

var task049Wire = regexp.MustCompile(`^\{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":\{"epoch":"[0-9a-f]{32}","generation":(0|[1-9][0-9]*)\}\}\n$`)

type task049Reply struct {
	status  int
	raw     []byte
	elapsed time.Duration
}

// task049Get sends one GET. The protocol headers are set unless bare is
// true; extra headers are added, so a repeated name is sent twice.
func task049Get(base, path string, bare bool, headers ...string) task049Reply {
	ginkgo.GinkgoHelper()
	request, err := http.NewRequest("GET", base+path, nil)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	if !bare {
		request.Header.Set("X-Haepari-Protocol", protocol)
		request.Header.Set("X-Haepari-Protocol-Min", "1")
		request.Header.Set("X-Haepari-Protocol-Max", "1")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Add(headers[i], headers[i+1])
	}
	start := time.Now()
	response, err := http.DefaultClient.Do(request)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return task049Reply{status: response.StatusCode, raw: raw, elapsed: time.Since(start)}
}

func task049Wait(base, query string) task049Reply {
	ginkgo.GinkgoHelper()
	return task049Get(base, "/v1/changes/wait?"+query, false)
}

// task049Marker checks the exact success bytes and decodes the marker.
func task049Marker(reply task049Reply) managed.ChangeMarker {
	ginkgo.GinkgoHelper()
	gomega.Expect(reply.status).To(gomega.Equal(200), string(reply.raw))
	gomega.Expect(task049Wire.Match(reply.raw)).To(gomega.BeTrue(), string(reply.raw))
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	gomega.Expect(json.Unmarshal(reply.raw, &envelope)).To(gomega.Succeed())
	gomega.Expect(envelope.Data).To(gomega.HaveLen(2))
	var marker struct {
		Data managed.ChangeMarker `json:"data"`
	}
	gomega.Expect(json.Unmarshal(reply.raw, &marker)).To(gomega.Succeed())
	return marker.Data
}

func task049Invalid(reply task049Reply, label string) {
	ginkgo.GinkgoHelper()
	gomega.Expect(reply.status).To(gomega.Equal(400), label)
	var envelope client.Envelope
	gomega.Expect(json.Unmarshal(reply.raw, &envelope)).To(gomega.Succeed(), label)
	gomega.Expect(envelope.Operation).To(gomega.Equal("changes.wait"), label)
	gomega.Expect(envelope.Error).NotTo(gomega.BeNil(), label)
	gomega.Expect(envelope.Error.Code).To(gomega.Equal("INVALID_REQUEST"), label)
	gomega.Expect(envelope.Error.Retry).To(gomega.Equal("none"), label)
}

func task049Current(s *runtimeServer) managed.ChangeMarker {
	m, _ := s.ledger.ChangeMarker()
	return m
}

// task049Commit makes one counted commit that changes nothing visible.
func task049Commit(s *runtimeServer) {
	ginkgo.GinkgoHelper()
	_, err := s.ledger.BindInstallation("installation-049")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}

// task049Arrival makes beforeChangesWait signal the first marker read.
func task049Arrival(s *runtimeServer) <-chan struct{} {
	arrived := make(chan struct{})
	var once sync.Once
	s.beforeChangesWait = func() { once.Do(func() { close(arrived) }) }
	return arrived
}

// task049Serve serves the runtime on its own socket behind wrap and returns
// the real Go client and the server.
func task049Serve(s *runtimeServer, wrap func(http.Handler) http.Handler) (*client.Client, *http.Server) {
	ginkgo.GinkgoHelper()
	t := ginkgo.GinkgoT()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.root.SocketPath, Net: "unix"})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(os.Chmod(s.root.SocketPath, 0600)).To(gomega.Succeed())
	server := &http.Server{Handler: wrap(s.routes())}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close(); <-done })
	c, err := client.Connect(context.Background(), s.root)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	t.Cleanup(c.Close)
	return c, server
}

// task049RowCounts counts the rows of every table.
func task049RowCounts(db *sql.DB) map[string]int {
	ginkgo.GinkgoHelper()
	counts := map[string]int{}
	rows, err := db.Query(`SELECT name FROM sqlite_schema WHERE type='table'`)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	var names []string
	for rows.Next() {
		var name string
		gomega.Expect(rows.Scan(&name)).To(gomega.Succeed())
		names = append(names, name)
	}
	gomega.Expect(rows.Close()).To(gomega.Succeed())
	for _, name := range names {
		var n int
		gomega.Expect(db.QueryRow(`SELECT COUNT(*) FROM "` + name + `"`).Scan(&n)).To(gomega.Succeed())
		counts[name] = n
	}
	return counts
}

// task049Workers starts the named worker loops by the worker-loop rule and
// registers their stop after the fixture's own cleanups.
func task049Workers(s *runtimeServer, loops ...string) {
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	for _, loop := range loops {
		switch loop {
		case "schedule":
			s.startWorker(func() { s.schedule(workerCtx) })
		case "reconcile":
			s.startWorker(func() { s.reconcilePeriodically(workerCtx) })
		case "locks":
			s.startWorker(func() { s.scheduleLocks(workerCtx) })
		default:
			ginkgo.Fail("unknown worker loop " + loop)
		}
	}
	ginkgo.DeferCleanup(func() { s.detachWorkers(); stopWorkers(); s.workers.Wait() })
}

var task049OtherEpoch = strings.Repeat("f", 32)

func task049Different(m managed.ChangeMarker) string {
	if m.Epoch == task049OtherEpoch {
		return strings.Repeat("e", 32)
	}
	return task049OtherEpoch
}

var _ = ginkgo.Describe("Task049ChangesWait", ginkgo.Label("integration"), func() {
	ginkgo.It("parses the closed query grammar and refuses everything else", func() {
		epoch := strings.Repeat("0123456789abcdef", 2)
		valid := map[string]struct {
			after   managed.ChangeMarker
			none    bool
			timeout time.Duration
		}{
			"after=none":                                 {none: true, timeout: 25 * time.Second},
			"after=none&timeout=0s":                      {none: true},
			"after=none&timeout=0":                       {none: true},
			"after=none&timeout=60s":                     {none: true, timeout: 60 * time.Second},
			"timeout=1500ms&after=" + epoch + ":5":       {after: managed.ChangeMarker{Epoch: epoch, Generation: 5}, timeout: 1500 * time.Millisecond},
			"after=" + epoch + "%3A18446744073709551615": {after: managed.ChangeMarker{Epoch: epoch, Generation: 18446744073709551615}, timeout: 25 * time.Second},
		}
		for raw, want := range valid {
			after, none, timeout, err := changesQuery(raw)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), raw)
			gomega.Expect(after).To(gomega.Equal(want.after), raw)
			gomega.Expect(none).To(gomega.Equal(want.none), raw)
			gomega.Expect(timeout).To(gomega.Equal(want.timeout), raw)
		}
		invalidAfter := []string{"", "NONE", " none", epoch, epoch + ":", epoch + ":01", epoch + ":-1", epoch + ":+1", epoch + ":1.0", epoch + ":1e3",
			epoch + ":18446744073709551616", epoch + ":" + strings.Repeat("1", 21), epoch[:31] + ":1", epoch + "a:1", strings.ToUpper(epoch) + ":1",
			epoch + ":1:2", epoch + ":1 ", epoch + ":١"}
		invalid := []string{"", "timeout=1s", "after=none&after=none", "after=none&timeout=1s&timeout=1s", "after=none&x=1", "after=none;timeout=1s",
			"after=none&timeout=61s", "after=none&timeout=-1s", "after=none&timeout=60.000000001s", "after=none&timeout=abc", "after=none&timeout=1h",
			"after=none&timeout=", "after=none&Timeout=1s", "%zz"}
		for _, value := range invalidAfter {
			invalid = append(invalid, "after="+url.QueryEscape(value))
		}
		f := newAttributionFixture()
		for _, raw := range invalid {
			_, _, _, err := changesQuery(raw)
			gomega.Expect(err).To(gomega.MatchError(managed.ErrInvalid), raw)
			task049Invalid(task049Wait(f.server.URL, raw), raw)
		}
		current := task049Current(f.s)
		reply := task049Wait(f.server.URL, "after="+current.Epoch+"%3A"+strconv.FormatUint(current.Generation, 10)+"&timeout=0s")
		gomega.Expect(task049Marker(reply)).To(gomega.Equal(current))
		gomega.Expect(task049Marker(task049Wait(f.server.URL, "after=none&timeout=60s"))).To(gomega.Equal(current))
		bare := task049Get(f.server.URL, "/v1/changes/wait?after=none", true)
		gomega.Expect(bare.status).To(gomega.Equal(400))
		gomega.Expect(string(bare.raw)).To(gomega.ContainSubstring(`"code":"PROTOCOL_UNSUPPORTED"`))
	})

	ginkgo.It("returns exact bytes at once for none, another epoch, a lower generation or a zero timeout", func() {
		f := newAttributionFixture()
		task049Commit(f.s)
		m := task049Current(f.s)
		gomega.Expect(m.Generation).To(gomega.BeNumerically(">", 0))
		for _, query := range []string{
			"after=none&timeout=60s",
			"after=" + task049Different(m) + ":" + strconv.FormatUint(m.Generation, 10) + "&timeout=60s",
			"after=" + m.Epoch + ":" + strconv.FormatUint(m.Generation-1, 10) + "&timeout=60s",
			"after=" + m.String() + "&timeout=0s",
		} {
			reply := task049Wait(f.server.URL, query)
			gomega.Expect(task049Marker(reply)).To(gomega.Equal(m), query)
			gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", 500*time.Millisecond), query)
		}
		task049Invalid(task049Wait(f.server.URL, "after="+m.Epoch+":"+strconv.FormatUint(m.Generation+1, 10)+"&timeout=60s"), "same epoch, higher generation")
		gomega.Expect(task049Current(f.s)).To(gomega.Equal(m))
	})

	ginkgo.It("returns the unchanged pair at the deadline and the next marker on a commit", func() {
		f := newAttributionFixture()
		m := task049Current(f.s)
		reply := task049Wait(f.server.URL, "after="+m.String()+"&timeout=300ms")
		gomega.Expect(task049Marker(reply)).To(gomega.Equal(m))
		gomega.Expect(reply.elapsed).To(gomega.BeNumerically(">=", 300*time.Millisecond))
		gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", 2*time.Second))
		timer := time.AfterFunc(100*time.Millisecond, func() {
			defer ginkgo.GinkgoRecover()
			task049Commit(f.s)
		})
		defer timer.Stop()
		reply = task049Wait(f.server.URL, "after="+m.String()+"&timeout=10s")
		gomega.Expect(task049Marker(reply)).To(gomega.Equal(managed.ChangeMarker{Epoch: m.Epoch, Generation: m.Generation + 1}))
		gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", time.Second))
	})

	ginkgo.It("never loses a commit between a read and a wait (R1-36)", func() {
		f := newAttributionFixture()
		m := task049Marker(task049Wait(f.server.URL, "after=none"))
		before := task049Get(f.server.URL, "/v1/jobs", false)
		gomega.Expect(before.status).To(gomega.Equal(200))
		receipt := f.submitAttributed("r136-first", "")
		gomega.Expect(string(before.raw)).NotTo(gomega.ContainSubstring(receipt.JobID))
		reply := task049Wait(f.server.URL, "after="+m.String()+"&timeout=10s")
		woken := task049Marker(reply)
		gomega.Expect(woken.Epoch).To(gomega.Equal(m.Epoch))
		gomega.Expect(woken.Generation).To(gomega.BeNumerically(">", m.Generation))
		gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", 500*time.Millisecond))
		gomega.Expect(string(task049Get(f.server.URL, "/v1/jobs", false).raw)).To(gomega.ContainSubstring(receipt.JobID))

		// The commit lands between the baseline and the snapshot: the snapshot
		// already shows it and the wait still returns at once.
		m = task049Marker(task049Wait(f.server.URL, "after=none"))
		second := f.submitAttributed("r136-second", "")
		gomega.Expect(string(task049Get(f.server.URL, "/v1/jobs", false).raw)).To(gomega.ContainSubstring(second.JobID))
		reply = task049Wait(f.server.URL, "after="+m.String()+"&timeout=10s")
		gomega.Expect(task049Marker(reply).Generation).To(gomega.BeNumerically(">", m.Generation))
		gomega.Expect(reply.elapsed).To(gomega.BeNumerically("<", 500*time.Millisecond))
	})

	ginkgo.It("holds no database connection while waiting", func() {
		f := newAttributionFixture()
		arrived := task049Arrival(f.s)
		m := task049Current(f.s)
		result := make(chan task049Reply, 1)
		go func() {
			defer ginkgo.GinkgoRecover()
			result <- task049Wait(f.server.URL, "after="+m.String()+"&timeout=5s")
		}()
		gomega.Eventually(arrived, 2*time.Second).Should(gomega.BeClosed())
		start := time.Now()
		task049Commit(f.s)
		gomega.Expect(time.Since(start)).To(gomega.BeNumerically("<", 500*time.Millisecond))
		var reply task049Reply
		gomega.Eventually(result, 2*time.Second).Should(gomega.Receive(&reply))
		gomega.Expect(task049Marker(reply).Generation).To(gomega.Equal(m.Generation + 1))
	})

	ginkgo.It("stops without writing on cancellation, disconnect and server close", func() {
		f := newAttributionFixture()
		m := task049Current(f.s)
		arrived := task049Arrival(f.s)
		ctx, cancel := context.WithCancel(context.Background())
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("GET", "/v1/changes/wait?after="+m.String()+"&timeout=60s", nil).WithContext(ctx)
		returned := make(chan time.Time, 1)
		go func() {
			f.s.changesWait(recorder, request)
			returned <- time.Now()
		}()
		gomega.Eventually(arrived, 2*time.Second).Should(gomega.BeClosed())
		cancelled := time.Now()
		cancel()
		var at time.Time
		gomega.Eventually(returned, time.Second).Should(gomega.Receive(&at))
		gomega.Expect(at.Sub(cancelled)).To(gomega.BeNumerically("<", 200*time.Millisecond))
		gomega.Expect(recorder.Body.Len()).To(gomega.BeZero())
		gomega.Expect(recorder.Header()).To(gomega.BeEmpty())

		// Through the client on the real socket, counting handlers in flight.
		var inFlight atomic.Int64
		c, server := task049Serve(f.s, func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/changes/wait" {
					inFlight.Add(1)
					defer inFlight.Add(-1)
				}
				next.ServeHTTP(w, r)
			})
		})
		ctx, cancel = context.WithCancel(context.Background())
		errs := make(chan error, 1)
		go func() {
			_, _, err := c.WaitChanges(ctx, &m, 60*time.Second)
			errs <- err
		}()
		gomega.Eventually(inFlight.Load, 2*time.Second).Should(gomega.Equal(int64(1)))
		cancel()
		var err error
		gomega.Eventually(errs, time.Second).Should(gomega.Receive(&err))
		gomega.Expect(errors.Is(err, context.Canceled)).To(gomega.BeTrue(), "%v", err)
		gomega.Eventually(inFlight.Load, time.Second).Should(gomega.BeZero())

		go func() {
			_, _, err := c.WaitChanges(context.Background(), &m, 60*time.Second)
			errs <- err
		}()
		gomega.Eventually(inFlight.Load, 2*time.Second).Should(gomega.Equal(int64(1)))
		gomega.Expect(server.Close()).To(gomega.Succeed())
		gomega.Eventually(errs, time.Second).Should(gomega.Receive(&err))
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Eventually(inFlight.Load, time.Second).Should(gomega.BeZero())
		gomega.Expect(task049Current(f.s)).To(gomega.Equal(m))
	})

	ginkgo.It("serves nested callers and ignores parent-context and grant headers", func() {
		t := ginkgo.GinkgoT()
		s, c, _ := availabilityFixture(t)
		gomega.Expect(s.ledger.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))).To(gomega.Succeed())
		grant, err := s.ledger.AcquireLock(managed.LockAcquireRequest{LockID: "review", RequestKey: "nested-grant", Holder: "nested"}, s.installationID(), nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		reserved, err := s.ledger.Reserve(managed.ReserveRequest{JobID: "queued-job", ExpectedJobRevision: 1, ExpectedConfigRevision: 1, ExpectedAvailabilityRevision: 1, MutationKey: "changes-parent"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		chain, err := s.ledger.RunnerParentChain(s.installationID(), "queued-job", reserved.LeaseGeneration)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		raw, err := json.Marshal(chain)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		t.Setenv(managed.ParentContextEnvironment, string(raw))
		before, err := s.ledger.Snapshot("queued-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m, envelope, err := c.WaitChanges(ctx, nil, managed.DefaultChangesWait)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(envelope.Operation).To(gomega.Equal("changes.wait"))
		start := time.Now()
		same, _, err := c.WaitChanges(ctx, &m, 200*time.Millisecond)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(same).To(gomega.Equal(m))
		gomega.Expect(time.Since(start)).To(gomega.BeNumerically(">=", 200*time.Millisecond))
		_, _, err = c.Wait(ctx, "queued-job", time.Second)
		var issue *client.Issue
		gomega.Expect(errors.As(err, &issue)).To(gomega.BeTrue(), "%v", err)
		gomega.Expect(issue.Code).To(gomega.Equal("NESTED_WAIT_REJECTED"))
		err = c.FollowEvents(ctx, "queued-job", client.EventsOptions{}, func(client.Record) error { return nil })
		gomega.Expect(errors.As(err, &issue)).To(gomega.BeTrue(), "%v", err)
		gomega.Expect(issue.Code).To(gomega.Equal("NESTED_WAIT_REJECTED"))
		after, err := s.ledger.Snapshot("queued-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(after).To(gomega.Equal(before))
		_, _, err = c.WaitChanges(ctx, &m, 61*time.Second)
		gomega.Expect(err).To(gomega.MatchError(managed.ErrInvalid))
		server := httptest.NewServer(s.routes())
		defer server.Close()
		task049Invalid(task049Get(server.URL, "/v1/changes/wait?after=none&timeout=61s", false, managed.ParentContextHeader, string(raw)), "nested 61s")
		reference, err := json.Marshal(managed.LockGrantReference{InstallationID: s.installationID(), LockID: "review", GrantID: grant.Current.GrantID, Generation: grant.Current.Generation})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		t.Setenv(managed.LockGrantEnvironment, string(reference))
		granted, _, err := c.WaitChanges(ctx, &m, 0)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(granted).To(gomega.Equal(m))
		gomega.Expect(task049Current(s)).To(gomega.Equal(m))
	})

	ginkgo.It("never advances on observation traffic, with or without client headers (R4-14)", func() {
		f := newAttributionFixture()
		refs := `["aq:git:repo:observer-049"]`
		active := f.submitAttributed("traffic-active", refs)
		finished := f.submitAttributed("traffic-finished", "")
		_, err := f.s.ledger.CancelQueued(finished.JobID, finished.JobRevision, "cancel-traffic")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		done, err := f.s.ledger.Snapshot(finished.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(done.JobState).To(gomega.Equal("finished"))
		f.acquireAttributed("review", "traffic-lock", refs)
		maxRefs := make([]string, managed.MaxContextRefs)
		for i := range maxRefs {
			id := strconv.Itoa(i)
			maxRefs[i] = "aq:" + strings.Repeat("a", 32) + ":" + strings.Repeat("b", 32) + ":" + id + strings.Repeat("x", 187-len(id))
			gomega.Expect(managed.ValidContextRef(maxRefs[i])).To(gomega.BeTrue())
			gomega.Expect(maxRefs[i]).To(gomega.HaveLen(managed.MaxContextRefBytes))
		}
		maxContext, err := json.Marshal(maxRefs)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		m := task049Current(f.s)
		counts := task049RowCounts(f.db)
		paths := []string{
			"/v1/hello", "/v1/resources", "/v1/resources/local-a", "/v1/jobs", "/v1/jobs?active=1", "/v1/jobs?attribution=1",
			"/v1/jobs/" + active.JobID, "/v1/jobs/" + active.JobID + "?attribution=1", "/v1/jobs/" + active.JobID + "/events",
			"/v1/jobs/" + finished.JobID + "/events?follow=1", "/v1/locks", "/v1/locks?active=1", "/v1/locks?attribution=1",
			"/v1/changes/wait?after=none", "/v1/changes/wait?after=" + m.String() + "&timeout=0s",
			"/aquarium/v1/describe", "/aquarium/v1/operations",
		}
		// TASK-050 (V78): the client-header audit is active. Every §4.2 header at
		// its maximum, and the duplicated variant, add one line per request and
		// never touch the store; requests without a §4.2 header add none.
		maxHeaders := auditHeaderPairs(auditMaxValues())
		audited := 0
		for _, headers := range [][]string{
			nil,
			{"Aquarium-Context", string(maxContext)},
			{"Aquarium-Context", string(maxContext), "Aquarium-Context", refs},
			maxHeaders,
			append(append([]string{}, maxHeaders...), "Aquarium-Client", "gul/1.0"),
		} {
			for _, path := range paths {
				reply := task049Get(f.server.URL, path, false, headers...)
				gomega.Expect(reply.status).To(gomega.Equal(200), path+" "+string(reply.raw))
				gomega.Expect(task049Current(f.s)).To(gomega.Equal(m), path)
			}
			if headers != nil {
				audited += len(paths)
			}
			lines := auditLines(f.root.Path)
			gomega.Expect(lines).To(gomega.HaveLen(audited))
			for _, line := range lines {
				gomega.Expect(auditRecord(line)["status"]).To(gomega.Equal(200.0))
			}
		}
		gomega.Expect(task049Marker(task049Wait(f.server.URL, "after="+m.String()+"&timeout=0s"))).To(gomega.Equal(m))
		gomega.Expect(task049RowCounts(f.db)).To(gomega.Equal(counts))
		gomega.Expect(f.s.audit.dropped.Load()).To(gomega.BeZero())
	})

	ginkgo.It("stays unchanged while idle workers run (negative control)", func() {
		t := ginkgo.GinkgoT()
		s, _, _ := availabilityFixture(t)
		_, err := s.ledger.SetAvailability(managed.AvailabilityRequest{MutationKey: "idle-pause", ResourceID: "local-a", ExpectedConfigRevision: 1, ExpectedAvailabilityRevision: 1, Reason: "maintenance"}, false)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		s.ledger.SetLockClock(platform.AdvisoryLockClock)
		gomega.Expect(s.ledger.LockStartup()).To(gomega.Succeed())
		gomega.Expect(s.ledger.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock","liveness_seconds":120}`))).To(gomega.Succeed())
		grant, err := s.ledger.AcquireLock(managed.LockAcquireRequest{LockID: "review", RequestKey: "idle-grant", Holder: "idle"}, s.installationID(), nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(grant.Current.State).To(gomega.Equal("granted"))
		task049Workers(s, "schedule", "reconcile", "locks")
		server := httptest.NewServer(s.routes())
		defer server.Close()
		baseline := task049Current(s)
		deadline := time.Now().Add(5500 * time.Millisecond)
		for time.Now().Before(deadline) {
			gomega.Expect(task049Marker(task049Wait(server.URL, "after="+baseline.String()+"&timeout=0s"))).To(gomega.Equal(baseline))
			time.Sleep(250 * time.Millisecond)
		}
		_, err = s.ledger.ReleaseLock(grant.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(task049Current(s).Generation).To(gomega.Equal(baseline.Generation + 1))
		gomega.Consistently(func() uint64 { return task049Current(s).Generation }, 1500*time.Millisecond, 100*time.Millisecond).Should(gomega.Equal(baseline.Generation + 1))
	})

	ginkgo.It("leaves every read-subset projection byte-identical across VM observations (D-CO-12)", func() {
		f := nativeVMFixture(ginkgo.GinkgoT(), "true")
		s := f.s
		prior, err := s.ledger.Snapshot("queued-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = s.ledger.Cancel(managed.CancelRequest{JobID: prior.JobID, ExpectedRevision: prior.JobRevision, MutationKey: "cancel-projection"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		fixed := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		s.ledger.SetLockClock(func() (time.Time, string, error) { return fixed, "", nil })
		gomega.Expect(s.ledger.LockStartup()).To(gomega.Succeed())
		gomega.Expect(s.ledger.RegisterResource([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))).To(gomega.Succeed())
		_, err = s.ledger.AcquireLockWithContextRefs(managed.LockAcquireRequest{LockID: "review", RequestKey: "projection-grant", Holder: "projection"}, []string{"aq:git:repo:projection-049"}, s.installationID(), nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		job := f.admit("vm-projection")
		details, err := json.Marshal(map[string]string{"schema": "haepari.vm-not-started/v1", "resource_id": f.spec.ID, "observation": "stopped"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(s.ledger.RecordQueueBlocker(job.JobID, job.JobRevision, managed.QueueBlocker{Reason: "vm_not_started", Details: details})).To(gomega.Succeed())
		observe := func(power string) {
			resources, err := s.ledger.VMResources()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(resources).To(gomega.HaveLen(1))
			_, err = s.ledger.ObserveVM(managed.VMObservation{ResourceID: f.spec.ID, ConfigRevision: f.spec.Revision, VMUUID: f.spec.VM.UTMVMUUID, Power: power, ExpectedObservationRevision: resources[0].ObservationRevision, EvidenceDigest: strings.Repeat("b", 64)})
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		}
		observe("stopped")
		server := httptest.NewServer(s.routes())
		defer server.Close()
		paths := []string{"/v1/resources", "/v1/resources/" + f.spec.ID, "/v1/jobs", "/v1/jobs?active=1", "/v1/jobs?attribution=1",
			"/v1/jobs/" + job.JobID, "/v1/jobs/" + job.JobID + "?attribution=1", "/v1/jobs/" + job.JobID + "/events",
			"/v1/locks", "/v1/locks?active=1", "/v1/locks?attribution=1"}
		capture := func() map[string]string {
			out := map[string]string{}
			for _, path := range paths {
				reply := task049Get(server.URL, path, false)
				gomega.Expect(reply.status).To(gomega.Equal(200), path)
				out[path] = string(reply.raw)
			}
			return out
		}
		first := capture()
		for _, step := range []struct {
			power   string
			counted bool
		}{{"stopped", false}, {"stopped", false}, {"uncertain", true}, {"started", true}} {
			before := task049Current(s)
			observe(step.power)
			want := before.Generation
			if step.counted {
				want++
			}
			gomega.Expect(task049Current(s)).To(gomega.Equal(managed.ChangeMarker{Epoch: before.Epoch, Generation: want}), step.power)
			gomega.Expect(capture()).To(gomega.Equal(first), step.power)
		}
	})
})

var _ = ginkgo.Describe("Task049ChangesWaitVM", ginkgo.Label("integration"), func() {
	ginkgo.It("does not advance while a refused VM Job is rescheduled, and advances on a power change (D-CO-12)", func() {
		f := nativeVMFixture(ginkgo.GinkgoT(), "true")
		s := f.s
		prior, err := s.ledger.Snapshot("queued-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = s.ledger.Cancel(managed.CancelRequest{JobID: prior.JobID, ExpectedRevision: prior.JobRevision, MutationKey: "cancel-empty-fixture"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		f.control.mu.Lock()
		f.control.states[f.spec.VM.UTMVMUUID] = "stopped"
		f.control.states["99999999-1111-4111-8111-111111111111"] = "started"
		f.control.mu.Unlock()
		job := f.admit("vm-refused")
		var closures atomic.Int64
		stopCounting := make(chan struct{})
		counted := make(chan struct{})
		go func() {
			defer close(counted)
			for {
				changed := s.ledger.Changes()
				select {
				case <-changed:
					closures.Add(1)
				case <-stopCounting:
					return
				}
			}
		}()
		ginkgo.DeferCleanup(func() { close(stopCounting); <-counted })
		task049Workers(s, "schedule")
		blockedEvents := func() int {
			batch, err := s.ledger.EventsAfter(job.JobID, 0, 1000)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			n := 0
			for _, e := range batch.Events {
				if e.Kind == "queue_blocked" {
					n++
				}
			}
			return n
		}
		observation := func() int64 {
			resources, err := s.ledger.VMResources()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(resources).To(gomega.HaveLen(1))
			return resources[0].ObservationRevision
		}
		blockerObservation := func() string {
			blocker, err := s.ledger.QueueBlocker(job.JobID)
			if err != nil || blocker == nil || blocker.Reason != "vm_not_started" {
				return ""
			}
			var details struct {
				Observation string `json:"observation"`
			}
			gomega.Expect(json.Unmarshal(blocker.Details, &details)).To(gomega.Succeed())
			return details.Observation
		}
		gomega.Eventually(blockerObservation, 15*time.Second, 50*time.Millisecond).Should(gomega.Equal("stopped"))
		gomega.Eventually(blockedEvents, 5*time.Second, 50*time.Millisecond).Should(gomega.BeNumerically(">=", 1))
		settled := observation()
		gomega.Eventually(observation, 15*time.Second, 50*time.Millisecond).Should(gomega.BeNumerically(">", settled))

		server := httptest.NewServer(s.routes())
		defer server.Close()
		m, r0, c0, events := task049Current(s), observation(), closures.Load(), blockedEvents()
		gomega.Eventually(observation, 15*time.Second, 50*time.Millisecond).Should(gomega.BeNumerically(">=", r0+5))
		gomega.Expect(task049Marker(task049Wait(server.URL, "after="+m.String()+"&timeout=0s"))).To(gomega.Equal(m))
		gomega.Expect(blockedEvents()).To(gomega.Equal(events))
		// The channel closes after the commit returns, so the count can trail
		// the observed revision briefly (r049a D2).
		gomega.Eventually(closures.Load, 5*time.Second, 50*time.Millisecond).Should(gomega.BeNumerically(">=", c0+5))
		f.control.mu.Lock()
		gomega.Expect(f.control.effects).To(gomega.BeEmpty())
		f.control.mu.Unlock()

		// An in-flight wait absorbs the uncounted wakes and keeps its deadline.
		c, err := client.Connect(context.Background(), s.root)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer c.Close()
		r1, c1 := observation(), closures.Load()
		start := time.Now()
		same, _, err := c.WaitChanges(context.Background(), &m, 2500*time.Millisecond)
		elapsed := time.Since(start)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(same).To(gomega.Equal(m))
		gomega.Expect(elapsed).To(gomega.BeNumerically(">=", 2500*time.Millisecond))
		gomega.Expect(elapsed).To(gomega.BeNumerically("<", 4*time.Second))
		gomega.Expect(observation()).To(gomega.BeNumerically(">=", r1+1))
		gomega.Expect(closures.Load()).To(gomega.BeNumerically(">=", c1+1))

		// Positive control: an unreadable status is a power change to uncertain.
		f.control.mu.Lock()
		if f.control.failStatus == nil {
			f.control.failStatus = map[string]bool{}
		}
		f.control.failStatus[f.spec.VM.UTMVMUUID] = true
		f.control.mu.Unlock()
		gomega.Eventually(func() uint64 { return task049Current(s).Generation }, 5*time.Second, 25*time.Millisecond).Should(gomega.BeNumerically(">", m.Generation))
		gomega.Eventually(blockerObservation, 5*time.Second, 25*time.Millisecond).Should(gomega.Equal("uncertain"))
		// Both the counted observation and the new blocker detail advanced it.
		gomega.Expect(task049Current(s).Generation).To(gomega.BeNumerically(">=", m.Generation+2))
		gomega.Expect(blockedEvents()).To(gomega.BeNumerically(">", events))

		// Steady uncertain: five more passes leave the marker unchanged.
		m, r0, events = task049Current(s), observation(), blockedEvents()
		gomega.Eventually(observation, 15*time.Second, 50*time.Millisecond).Should(gomega.BeNumerically(">=", r0+5))
		gomega.Expect(task049Marker(task049Wait(server.URL, "after="+m.String()+"&timeout=0s"))).To(gomega.Equal(m))
		gomega.Expect(blockedEvents()).To(gomega.Equal(events))
		snapshot, err := s.ledger.Snapshot(job.JobID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(snapshot.JobState).To(gomega.Equal("queued"))
	})
})

var _ = ginkgo.Describe("Task049ChangesWaitRace", ginkgo.Label("integration"), func() {
	ginkgo.It("wakes a wait whose commit lands between the marker read and the select", func() {
		f := newAttributionFixture()
		reached := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		f.s.beforeChangesWait = func() {
			once.Do(func() {
				close(reached)
				<-release
			})
		}
		m := task049Current(f.s)
		result := make(chan task049Reply, 1)
		go func() {
			defer ginkgo.GinkgoRecover()
			result <- task049Wait(f.server.URL, "after="+m.String()+"&timeout=5s")
		}()
		gomega.Eventually(reached, 2*time.Second).Should(gomega.BeClosed())
		task049Commit(f.s)
		released := time.Now()
		close(release)
		var reply task049Reply
		gomega.Eventually(result, 2*time.Second).Should(gomega.Receive(&reply))
		gomega.Expect(time.Since(released)).To(gomega.BeNumerically("<", time.Second))
		gomega.Expect(task049Marker(reply).Generation).To(gomega.Equal(m.Generation + 1))
	})

	ginkgo.It("keeps every waiter monotonic under a stream of commits", func() {
		f := newAttributionFixture()
		start := task049Current(f.s)
		target := start.Generation + 200
		type observation struct {
			marker  managed.ChangeMarker
			elapsed time.Duration
		}
		results := make([][]observation, 4)
		var waiters sync.WaitGroup
		for i := range results {
			waiters.Add(1)
			go func() {
				defer ginkgo.GinkgoRecover()
				defer waiters.Done()
				last := start
				for last.Generation < target {
					reply := task049Wait(f.server.URL, "after="+last.String()+"&timeout=2s")
					next := task049Marker(reply)
					results[i] = append(results[i], observation{next, reply.elapsed})
					last = next
				}
			}()
		}
		committer := make(chan struct{})
		go func() {
			defer ginkgo.GinkgoRecover()
			defer close(committer)
			for range 200 {
				task049Commit(f.s)
				time.Sleep(5 * time.Millisecond)
			}
		}()
		waiters.Wait()
		<-committer
		for i, sequence := range results {
			previous := start
			for _, o := range sequence {
				gomega.Expect(o.marker.Epoch).To(gomega.Equal(start.Epoch), "waiter %d", i)
				gomega.Expect(o.marker.Generation).To(gomega.BeNumerically(">=", previous.Generation), "waiter %d", i)
				if o.elapsed < 2*time.Second {
					gomega.Expect(o.marker.Generation).To(gomega.BeNumerically(">", previous.Generation), "waiter %d", i)
				}
				previous = o.marker
			}
			gomega.Expect(previous.Generation).To(gomega.Equal(target), "waiter %d", i)
		}
		gomega.Expect(task049Current(f.s)).To(gomega.Equal(managed.ChangeMarker{Epoch: start.Epoch, Generation: target}))
	})
})
