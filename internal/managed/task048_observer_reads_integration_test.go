//go:build integration

package managed

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// legacyQueuePositionQuery is the v0.1.1 statement, kept verbatim to prove the
// index-driven rewrite returns the same value.
const legacyQueuePositionQuery = `SELECT COUNT(*)+1 FROM managed_jobs j JOIN managed_admissions a ON a.job_id=j.id WHERE j.resource_id=? AND j.state='queued' AND a.sequence<?`

type observerFixture struct {
	db   *sql.DB
	l    *Ledger
	path string
}

func newObserverFixture(limit int, resources ...string) observerFixture {
	t := ginkgo.GinkgoT()
	path := filepath.Join(t.TempDir(), "observer.sqlite")
	db, l := openLedger(t, path, limit)
	t.Cleanup(func() { db.Close() })
	_, err := l.BindInstallation("local-observer")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	observerResources(l, resources...)
	return observerFixture{db: db, l: l, path: path}
}

func observerResources(l *Ledger, ids ...string) {
	for _, id := range ids {
		r := validResource()
		r.ID = id
		gomega.Expect(l.RegisterResource(encode(ginkgo.GinkgoT(), r))).To(gomega.Succeed(), id)
	}
}

func observerAdmit(l *Ledger, id, resource string, refs []string) Receipt {
	job := validJob()
	job.ResourceID = resource
	receipt, err := contextRefsAdmit(l, encode(ginkgo.GinkgoT(), job), "key-"+id, id, refs)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), id)
	return receipt
}

func observerCancel(l *Ledger, id string) {
	_, err := l.CancelQueued(id, 1, "cancel-"+id)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), id)
}

func observerReserve(l *Ledger, id string) {
	receipt, err := l.Reserve(ReserveRequest{JobID: id, ExpectedJobRevision: 1, ExpectedConfigRevision: 1, ExpectedAvailabilityRevision: 1, MutationKey: "reserve-" + id})
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), id)
	gomega.Expect(receipt.JobState).To(gomega.Equal("preparing"), id)
}

func observerAcquire(f *lockFixture, lock, key string, refs []string) LockReply {
	reply, err := f.ledger.AcquireLockWithContextRefs(LockAcquireRequest{LockID: lock, RequestKey: key, Holder: "holder-" + key}, refs, "installation-lock-test", nil)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), key)
	return reply
}

func observerAuxLock(f *lockFixture) {
	gomega.Expect(f.ledger.RegisterOnlyLocal([]byte(`{"schema":"haepari.resource/v1","id":"aux","kind":"lock"}`))).To(gomega.Succeed())
}

func legacyJobIDs(entries []JobEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.Receipt.JobID)
	}
	return ids
}

func attributedJobIDs(entries []AttributedJobEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.Receipt.JobID)
	}
	return ids
}

func legacyLockKeys(requests []LockRequest) []string {
	keys := make([]string, 0, len(requests))
	for _, r := range requests {
		keys = append(keys, r.RequestKey)
	}
	return keys
}

func marshalString(value any) string {
	raw, err := json.Marshal(value)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return string(raw)
}

// rawRows decodes one list of a marshaled page as raw key maps, so absent and
// empty values stay distinguishable.
func rawRows(value any, list string) []map[string]json.RawMessage {
	var top map[string]json.RawMessage
	gomega.Expect(json.Unmarshal([]byte(marshalString(value)), &top)).To(gomega.Succeed())
	var rows []map[string]json.RawMessage
	gomega.Expect(json.Unmarshal(top[list], &rows)).To(gomega.Succeed())
	return rows
}

func walkActiveJobs(l *Ledger, q JobsQuery) ([]string, int) {
	var ids []string
	pages := 0
	for {
		page, err := l.JobsPage(q)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		pages++
		ids = append(ids, legacyJobIDs(page.Jobs)...)
		if !page.More {
			gomega.Expect(page.NextCursor).To(gomega.BeEmpty())
			return ids, pages
		}
		q.Cursor = page.NextCursor
	}
}

func walkLocks(l *Ledger, q LocksQuery) ([]LockRequest, int) {
	var rows []LockRequest
	pages := 0
	for {
		page, err := l.LocksQueryPage(q)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		pages++
		rows = append(rows, page.Requests...)
		if !page.More {
			gomega.Expect(page.NextCursor).To(gomega.BeEmpty())
			return rows, pages
		}
		q.Cursor = page.NextCursor
	}
}

func tableColumns(db *sql.DB, table string) []string {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var name string
		gomega.Expect(rows.Scan(&name)).To(gomega.Succeed())
		columns = append(columns, name)
	}
	gomega.Expect(rows.Err()).To(gomega.Succeed())
	gomega.Expect(columns).NotTo(gomega.BeEmpty(), table)
	return columns
}

// cloneRows inserts count copies of one template row with explicit sequences
// base+1..base+count. Overrides replace columns; every other column is copied.
// The ledger pool has one connection, so columns are read before the
// transaction opens.
func cloneRows(tx *sql.Tx, columns []string, table, where string, arg any, count int, overrides map[string]string) {
	exprs := make([]string, len(columns))
	for i, column := range columns {
		if expr, ok := overrides[column]; ok {
			exprs[i] = expr
		} else {
			exprs[i] = "src." + column
		}
	}
	query := fmt.Sprintf(`WITH RECURSIVE n(k) AS (SELECT 1 UNION ALL SELECT k+1 FROM n WHERE k<%d) INSERT INTO %s(%s) SELECT %s FROM n, %s AS src WHERE %s`,
		count, table, strings.Join(columns, ","), strings.Join(exprs, ","), table, where)
	result, err := tx.Exec(query, arg)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), table)
	inserted, err := result.RowsAffected()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(inserted).To(gomega.Equal(int64(count)), table)
}

// cloneJobHistory copies the finished template Job count times, with its
// admission, Job row and input reference, under fresh ids and keys.
func cloneJobHistory(db *sql.DB, template string, count int) int64 {
	var base int64
	gomega.Expect(db.QueryRow(`SELECT MAX(sequence) FROM managed_admissions`).Scan(&base)).To(gomega.Succeed())
	seq := fmt.Sprintf("(%d+n.k)", base)
	id := fmt.Sprintf("printf('hist-%%06d',%s)", seq)
	key := fmt.Sprintf("printf('hist-key-%%06d',%s)", seq)
	admissions, jobs, inputs := tableColumns(db, "managed_admissions"), tableColumns(db, "managed_jobs"), tableColumns(db, "managed_job_inputs")
	tx, err := db.Begin()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer tx.Rollback()
	cloneRows(tx, admissions, "managed_admissions", "src.job_id=?", template, count, map[string]string{
		"sequence": seq, "job_id": id, "request_key": key,
		"identity_json": fmt.Sprintf("CAST(json_set(src.identity_json,'$.sequence',%s,'$.request_key',%s) AS BLOB)", seq, key),
	})
	cloneRows(tx, jobs, "managed_jobs", "src.id=?", template, count, map[string]string{
		"id": id, "request_key": key,
		"result_json": fmt.Sprintf("CAST(json_set(src.result_json,'$.job_id',%s) AS BLOB)", id),
	})
	cloneRows(tx, inputs, "managed_job_inputs", "src.job_id=?", template, count, map[string]string{"job_id": id})
	gomega.Expect(tx.Commit()).To(gomega.Succeed())
	return base
}

// cloneLockHistory copies the cancelled template request count times. The
// request_json sequence must equal the column, because the page advances its
// cursor from the decoded request.
func cloneLockHistory(db *sql.DB, template string, count int) int64 {
	var base int64
	gomega.Expect(db.QueryRow(`SELECT MAX(sequence) FROM managed_lock_requests`).Scan(&base)).To(gomega.Succeed())
	seq := fmt.Sprintf("(%d+n.k)", base)
	id := fmt.Sprintf("printf('ffff%%028x',%s)", seq)
	key := fmt.Sprintf("printf('hist-%%06d',%s)", seq)
	columns := tableColumns(db, "managed_lock_requests")
	tx, err := db.Begin()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer tx.Rollback()
	cloneRows(tx, columns, "managed_lock_requests", "src.request_id=?", template, count, map[string]string{
		"sequence": seq, "request_id": id, "request_key": key, "grant_id": "NULL",
		"request_json": fmt.Sprintf("CAST(json_set(src.request_json,'$.sequence',%s,'$.request_id',%s,'$.request_key',%s) AS BLOB)", seq, id, key),
	})
	gomega.Expect(tx.Commit()).To(gomega.Succeed())
	return base
}

func explainLines(db *sql.DB, query string, args ...any) []string {
	rows, err := db.Query(`EXPLAIN QUERY PLAN `+query, args...)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		gomega.Expect(rows.Scan(&id, &parent, &unused, &detail)).To(gomega.Succeed())
		lines = append(lines, detail)
	}
	gomega.Expect(rows.Err()).To(gomega.Succeed())
	return lines
}

func expectJobIndexPlan(lines []string) {
	gomega.Expect(lines).To(gomega.ContainElement("SCAN j USING INDEX managed_jobs_unfinished"), strings.Join(lines, "\n"))
	gomega.Expect(lines).To(gomega.ContainElement(gomega.SatisfyAll(gomega.HavePrefix("SEARCH a USING "), gomega.ContainSubstring("(job_id=?"))), strings.Join(lines, "\n"))
	scanA := regexp.MustCompile(`^SCAN a( |$)`)
	for _, line := range lines {
		gomega.Expect(scanA.MatchString(line)).To(gomega.BeFalse(), line)
	}
}

func expectLockIndexPlan(lines []string) {
	gomega.Expect(lines).To(gomega.ContainElement(gomega.HavePrefix("SEARCH managed_lock_requests USING INDEX managed_lock_requests_active (sequence>?")), strings.Join(lines, "\n"))
}

// inflateResult appends k valid artifacts to a finished Job's stored result,
// keeping its verdict, so a page reaches its byte budget.
func inflateResult(db *sql.DB, jobID string, k int) {
	var raw []byte
	gomega.Expect(db.QueryRow(`SELECT result_json FROM managed_jobs WHERE id=?`, jobID).Scan(&raw)).To(gomega.Succeed())
	result, err := DecodeResult(raw)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	for i := range k {
		result.Artifacts = append(result.Artifacts, ResultArtifact{Path: fmt.Sprintf("artifacts/a%04d.bin", i), SizeBytes: 1, SHA256: strings.Repeat("ab", 32)})
	}
	out, err := json.Marshal(result)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	_, err = DecodeResult(out)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	_, err = db.Exec(`UPDATE managed_jobs SET result_json=? WHERE id=?`, out, jobID)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}

func entrySizes(entries any) []int {
	raw := marshalString(entries)
	var rows []json.RawMessage
	gomega.Expect(json.Unmarshal([]byte(raw), &rows)).To(gomega.Succeed())
	sizes := make([]int, 0, len(rows))
	for _, row := range rows {
		sizes = append(sizes, len(row))
	}
	return sizes
}

func sum(values []int) int {
	total := 0
	for _, v := range values {
		total += v
	}
	return total
}

var _ = ginkgo.Describe("Task048ObserverReads", ginkgo.Label("integration"), func() {
	ginkgo.It("projects suite and the first recorded refs on Job rows and omits absent refs", func() {
		f := newObserverFixture(1, "local-a")
		observerAdmit(f.l, "job-1", "local-a", []string{refA, refB})
		observerAdmit(f.l, "job-2", "local-a", nil)
		replay, err := contextRefsAdmit(f.l, encode(ginkgo.GinkgoT(), validJob()), "key-job-1", "job-unused", []string{refC})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay.JobID).To(gomega.Equal("job-1"))
		attributed, err := f.l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(attributedJobIDs(attributed.Jobs)).To(gomega.Equal([]string{"job-1", "job-2"}))
		gomega.Expect(attributed.Jobs[0].Suite).To(gomega.Equal("build"))
		gomega.Expect(attributed.Jobs[0].ContextRefs).To(gomega.Equal([]string{refA, refB}))
		rows := rawRows(attributed, "jobs")
		gomega.Expect(rows[1]).To(gomega.HaveKey("suite"))
		gomega.Expect(rows[1]).NotTo(gomega.HaveKey("context_refs"))
		legacy, err := f.l.JobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		legacyRaw := marshalString(legacy)
		gomega.Expect(legacyRaw).NotTo(gomega.ContainSubstring(`"suite"`))
		gomega.Expect(legacyRaw).NotTo(gomega.ContainSubstring(`"context_refs"`))
		for _, row := range rows {
			delete(row, "suite")
			delete(row, "context_refs")
		}
		gomega.Expect(rows).To(gomega.Equal(rawRows(legacy, "jobs")))
		suite, refs, err := f.l.JobAttribution("job-1")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(suite).To(gomega.Equal("build"))
		gomega.Expect(refs).To(gomega.Equal([]string{refA, refB}))
		_, refs, err = f.l.JobAttribution("job-2")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.BeNil())
		_, _, err = f.l.JobAttribution("job-missing")
		gomega.Expect(err).To(gomega.MatchError(ErrNotFound))
		// A spec without a suite key is absent, not invalid.
		_, err = f.db.Exec(`UPDATE managed_admissions SET spec_json=CAST(json_remove(spec_json,'$.suite') AS BLOB) WHERE job_id='job-2'`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		suite, _, err = f.l.JobAttribution("job-2")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(suite).To(gomega.BeEmpty())
		attributed, err = f.l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(rawRows(attributed, "jobs")[1]).NotTo(gomega.HaveKey("suite"))
	})

	ginkgo.It("keeps suite and refs readable after the Job is purged to a tombstone", func() {
		f := newObserverFixture(1, "local-a")
		observerAdmit(f.l, "job-1", "local-a", []string{refA})
		observerCancel(f.l, "job-1")
		gomega.Expect(f.l.RetainAdmissionTombstone("job-1")).To(gomega.Succeed())
		page, err := f.l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(page.Jobs).To(gomega.HaveLen(1))
		gomega.Expect(page.Jobs[0].Receipt.ResultStatus).To(gomega.Equal("unavailable"))
		gomega.Expect(page.Jobs[0].Suite).To(gomega.Equal("build"))
		gomega.Expect(page.Jobs[0].ContextRefs).To(gomega.Equal([]string{refA}))
		suite, refs, err := f.l.JobAttribution("job-1")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(suite).To(gomega.Equal("build"))
		gomega.Expect(refs).To(gomega.Equal([]string{refA}))
	})

	ginkgo.It("projects refs only on opted-in lock rows of a mixed page", func() {
		f := newLockFixture()
		r1 := observerAcquire(f, "review", "r1", nil)
		r2 := observerAcquire(f, "review", "r2", []string{refA})
		r3 := observerAcquire(f, "review", "r3", []string{refB})
		gomega.Expect([]string{r1.Current.State, r2.Current.State, r3.Current.State}).To(gomega.Equal([]string{"granted", "queued", "queued"}))
		_, err := f.ledger.CancelLock(r3.Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		attributed, err := f.ledger.AttributedLocksPage(LocksQuery{LockID: "review", Limit: 100})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(attributed.Requests).To(gomega.HaveLen(3))
		gomega.Expect(attributed.Requests[0].ContextRefs).To(gomega.BeNil())
		gomega.Expect(attributed.Requests[1].ContextRefs).To(gomega.Equal([]string{refA}))
		gomega.Expect(attributed.Requests[2].ContextRefs).To(gomega.Equal([]string{refB}))
		gomega.Expect(rawRows(attributed, "requests")[0]).NotTo(gomega.HaveKey("context_refs"))
		for _, legacy := range []func() (LockList, error){
			func() (LockList, error) { return f.ledger.LocksPage("review", "", 100) },
			func() (LockList, error) { return f.ledger.LocksList("review") },
			func() (LockList, error) { return f.ledger.LocksQueryPage(LocksQuery{LockID: "review", Limit: 100}) },
		} {
			page, err := legacy()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(page.Requests).To(gomega.HaveLen(3))
			for i := range page.Requests {
				gomega.Expect(page.Requests[i]).To(gomega.Equal(attributed.Requests[i].LockRequest))
			}
			gomega.Expect(marshalString(page)).NotTo(gomega.ContainSubstring("context_refs"))
		}
	})

	ginkgo.It("never adds refs to lock replies, inspection or stored request_json (reuse inventory)", func() {
		f := newLockFixture()
		granted := observerAcquire(f, "review", "granted", []string{refA})
		queued := observerAcquire(f, "review", "queued", []string{refB})
		replies := []any{granted, queued}
		claim, err := f.ledger.ClaimLock(granted.Current.RequestID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		inspect, err := f.ledger.InspectLockRequest(queued.Current.RequestID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		renew, err := f.ledger.RenewLock(granted.Current.GrantID, nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		cancel, err := f.ledger.CancelLock(queued.Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		release, err := f.ledger.ReleaseLock(granted.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		replies = append(replies, claim, inspect, renew, cancel, release)
		for _, reply := range replies {
			gomega.Expect(marshalString(reply)).NotTo(gomega.ContainSubstring("context_refs"))
		}
		gomega.Expect(countQuery(f.db, `SELECT COUNT(*) FROM managed_lock_requests WHERE instr(CAST(request_json AS TEXT),'context_refs')>0`)).To(gomega.BeZero())
		gomega.Expect(contextRefsCount(f.db, "managed_context_refs")).To(gomega.Equal(2))
	})

	ginkgo.It("filters active Jobs with unchanged queue positions and refuses active with a state", func() {
		f := newObserverFixture(2, "local-a", "local-p")
		for _, job := range [][2]string{{"q1", "local-a"}, {"p", "local-p"}, {"f", "local-a"}, {"q2", "local-a"}, {"x", "local-a"}} {
			observerAdmit(f.l, job[0], job[1], nil)
		}
		observerReserve(f.l, "p")
		observerCancel(f.l, "f")
		observerCancel(f.l, "x")
		gomega.Expect(f.l.RetainAdmissionTombstone("x")).To(gomega.Succeed())
		all, err := f.l.JobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		positions := map[string]int64{}
		for _, e := range all.Jobs {
			positions[e.Receipt.JobID] = e.QueuePosition
		}
		active, err := f.l.JobsPage(JobsQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(active.Jobs)).To(gomega.Equal([]string{"q1", "p", "q2"}))
		for _, e := range active.Jobs {
			gomega.Expect(e.QueuePosition).To(gomega.Equal(positions[e.Receipt.JobID]), e.Receipt.JobID)
		}
		gomega.Expect([]int64{positions["q1"], positions["q2"]}).To(gomega.Equal([]int64{1, 2}))
		filtered, err := f.l.JobsPage(JobsQuery{Active: true, Resource: "local-a", Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(filtered.Jobs)).To(gomega.Equal([]string{"q1", "q2"}))
		_, err = f.l.JobsPage(JobsQuery{Active: true, State: "queued", Limit: 10})
		gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
		_, err = f.l.AttributedJobsPage(JobsQuery{Active: true, State: "queued", Limit: 10})
		gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
	})

	ginkgo.It("filters active lock requests to queued and granted, with the lock filter", func() {
		f := newLockFixture()
		f.update(1, 120, 21600)
		observerAuxLock(f)
		a := observerAcquire(f, "review", "a", nil)
		observerAcquire(f, "review", "b", nil)
		_, err := f.ledger.ReleaseLock(a.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		seconds := int64(1)
		_, err = f.ledger.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "c", Holder: "holder-c", QueueSeconds: &seconds}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		d := observerAcquire(f, "review", "d", nil)
		_, err = f.ledger.CancelLock(d.Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		observerAcquire(f, "review", "e", nil)
		observerAcquire(f, "aux", "x", nil)
		f.now = f.now.Add(2 * time.Second)
		gomega.Expect(f.ledger.SweepLocks()).To(gomega.Succeed())
		states := map[string]string{}
		for _, r := range f.list().Requests {
			states[r.RequestKey] = r.State
		}
		gomega.Expect(states).To(gomega.Equal(map[string]string{"a": "released", "b": "granted", "c": "queue_expired", "d": "cancelled", "e": "queued"}))
		active, err := f.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(active.Requests)).To(gomega.Equal([]string{"b", "e", "x"}))
		review, err := f.ledger.LocksQueryPage(LocksQuery{Active: true, LockID: "review", Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(review.Requests)).To(gomega.Equal([]string{"b", "e"}))
		walked, pages := walkLocks(f.ledger, LocksQuery{Active: true, Limit: 1})
		gomega.Expect(legacyLockKeys(walked)).To(gomega.Equal([]string{"b", "e", "x"}))
		gomega.Expect(pages).To(gomega.Equal(3))
		for _, limit := range []int{0, 101} {
			_, err = f.ledger.LocksQueryPage(LocksQuery{Limit: limit})
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
			_, err = f.ledger.AttributedLocksPage(LocksQuery{Limit: limit})
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
			_, err = f.ledger.LocksPage("", "", limit)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
		}
	})

	ginkgo.It("encodes empty pages as [] and never null", func() {
		f := newLockFixture()
		page, err := f.ledger.LocksPage("", "", 10)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marshalString(page)).To(gomega.ContainSubstring(`"requests":[]`))
		a := observerAcquire(f, "review", "a", nil)
		_, err = f.ledger.ReleaseLock(a.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		queryPage, err := f.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		attributed, err := f.ledger.AttributedLocksPage(LocksQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, raw := range []string{marshalString(queryPage), marshalString(attributed)} {
			gomega.Expect(raw).To(gomega.ContainSubstring(`"requests":[]`))
			gomega.Expect(raw).NotTo(gomega.ContainSubstring("null"))
		}

		jobs := newObserverFixture(1, "local-a")
		empty, err := jobs.l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marshalString(empty)).To(gomega.Equal(`{"jobs":[],"more":false}`))
		observerAdmit(jobs.l, "done", "local-a", nil)
		observerCancel(jobs.l, "done")
		legacy, err := jobs.l.JobsPage(JobsQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		activeAttributed, err := jobs.l.AttributedJobsPage(JobsQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marshalString(legacy)).To(gomega.Equal(`{"jobs":[],"more":false}`))
		gomega.Expect(marshalString(activeAttributed)).To(gomega.Equal(`{"jobs":[],"more":false}`))
	})

	ginkgo.It("binds the active filter into cursors and lets a walk switch projection", func() {
		f := newObserverFixture(1, "local-a", "local-b")
		for _, id := range []string{"j1", "j2", "j3"} {
			observerAdmit(f.l, id, "local-a", nil)
		}
		observerAdmit(f.l, "k1", "local-b", nil)
		active, err := f.l.JobsPage(JobsQuery{Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		plain, err := f.l.JobsPage(JobsQuery{Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, q := range []JobsQuery{
			{Cursor: active.NextCursor, Limit: 1},
			{Cursor: plain.NextCursor, Active: true, Limit: 1},
			{Cursor: active.NextCursor, Active: true, Resource: "local-b", Limit: 1},
		} {
			_, err = f.l.JobsPage(q)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
			_, err = f.l.AttributedJobsPage(q)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
		}
		switched, err := f.l.AttributedJobsPage(JobsQuery{Cursor: active.NextCursor, Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(attributedJobIDs(switched.Jobs)).To(gomega.Equal([]string{"j2"}))
		back, err := f.l.JobsPage(JobsQuery{Cursor: switched.NextCursor, Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(back.Jobs)).To(gomega.Equal([]string{"j3"}))

		resources, err := f.l.ResourcesPage("", 1)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.l.ResourcesPage(resources.NextCursor, 1)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		forged, err := decodePageCursor(resources.NextCursor)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		forged.Active = true
		_, err = f.l.ResourcesPage(encodePageCursor(forged), 1)
		gomega.Expect(err).To(gomega.MatchError(ErrInvalid))

		locks := newLockFixture()
		observerAuxLock(locks)
		for _, key := range []string{"l1", "l2", "l3"} {
			observerAcquire(locks, "review", key, nil)
		}
		observerAcquire(locks, "aux", "a1", nil)
		activeLocks, err := locks.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		plainLocks, err := locks.ledger.LocksQueryPage(LocksQuery{Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, q := range []LocksQuery{
			{Cursor: activeLocks.NextCursor, Limit: 1},
			{Cursor: plainLocks.NextCursor, Active: true, Limit: 1},
			{Cursor: activeLocks.NextCursor, Active: true, LockID: "aux", Limit: 1},
		} {
			_, err = locks.ledger.LocksQueryPage(q)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
			_, err = locks.ledger.AttributedLocksPage(q)
			gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
		}
		_, err = locks.ledger.LocksPage("", activeLocks.NextCursor, 1)
		gomega.Expect(err).To(gomega.MatchError(ErrInvalid))
		switchedLocks, err := locks.ledger.AttributedLocksPage(LocksQuery{Cursor: activeLocks.NextCursor, Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(switchedLocks.Requests).To(gomega.HaveLen(1))
		gomega.Expect(switchedLocks.Requests[0].RequestKey).To(gomega.Equal("l2"))
	})

	ginkgo.It("keeps Job continuation stable while states change (EP-05 check 3)", func() {
		f := newObserverFixture(2, "local-a", "local-b")
		for _, job := range [][2]string{{"j1", "local-a"}, {"j2", "local-a"}, {"j3", "local-a"}, {"j4", "local-b"}, {"j5", "local-a"}, {"j6", "local-a"}} {
			observerAdmit(f.l, job[0], job[1], nil)
		}
		w := JobsQuery{Active: true, Limit: 2}
		wa := JobsQuery{Active: true, Resource: "local-a", Limit: 2}
		w1, err := f.l.JobsPage(w)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		wa1, err := f.l.JobsPage(wa)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(w1.Jobs)).To(gomega.Equal([]string{"j1", "j2"}))
		gomega.Expect(legacyJobIDs(wa1.Jobs)).To(gomega.Equal([]string{"j1", "j2"}))
		observerCancel(f.l, "j3")
		observerCancel(f.l, "j1")
		observerReserve(f.l, "j4")
		observerAdmit(f.l, "j7", "local-a", nil)
		w.Cursor = w1.NextCursor
		w2, err := f.l.JobsPage(w)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(w2.Jobs)).To(gomega.Equal([]string{"j4", "j5"}))
		gomega.Expect(w2.More).To(gomega.BeTrue())
		gomega.Expect(w2.Jobs[1].QueuePosition).To(gomega.Equal(int64(2)))
		w.Cursor = w2.NextCursor
		w3, err := f.l.JobsPage(w)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(w3.Jobs)).To(gomega.Equal([]string{"j6"}))
		gomega.Expect(w3.More).To(gomega.BeFalse())
		gomega.Expect(w3.NextCursor).To(gomega.BeEmpty())
		wa.Cursor = wa1.NextCursor
		wa2, err := f.l.JobsPage(wa)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(wa2.Jobs)).To(gomega.Equal([]string{"j5", "j6"}))
		gomega.Expect(wa2.More).To(gomega.BeFalse())
		fresh, _ := walkActiveJobs(f.l, JobsQuery{Active: true, Limit: 2})
		gomega.Expect(fresh).To(gomega.Equal([]string{"j2", "j4", "j5", "j6", "j7"}))
		fresh, _ = walkActiveJobs(f.l, JobsQuery{Active: true, Resource: "local-a", Limit: 2})
		gomega.Expect(fresh).To(gomega.Equal([]string{"j2", "j5", "j6", "j7"}))
	})

	ginkgo.It("keeps lock continuation stable while states change (EP-05 check 3)", func() {
		f := newLockFixture()
		f.update(1, 120, 21600)
		observerAuxLock(f)
		replies := map[string]LockReply{}
		for _, req := range [][2]string{{"review", "l1"}, {"review", "l2"}, {"review", "l3"}, {"aux", "a1"}, {"review", "l4"}, {"review", "l5"}, {"review", "l6"}} {
			replies[req[1]] = observerAcquire(f, req[0], req[1], nil)
		}
		gomega.Expect(replies["l1"].Current.State).To(gomega.Equal("granted"))
		gomega.Expect(replies["a1"].Current.State).To(gomega.Equal("granted"))
		v := LocksQuery{Active: true, Limit: 2}
		vr := LocksQuery{Active: true, LockID: "review", Limit: 2}
		v1, err := f.ledger.LocksQueryPage(v)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		vr1, err := f.ledger.LocksQueryPage(vr)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(v1.Requests)).To(gomega.Equal([]string{"l1", "l2"}))
		gomega.Expect(legacyLockKeys(vr1.Requests)).To(gomega.Equal([]string{"l1", "l2"}))
		_, err = f.ledger.ReleaseLock(replies["l1"].Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		f.update(2, 120, 21600)
		_, err = f.ledger.CancelLock(replies["l4"].Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		observerAcquire(f, "review", "l7", nil)
		gomega.Expect(f.ledger.SweepLocks()).To(gomega.Succeed())
		states := map[string]string{}
		for _, r := range f.list().Requests {
			states[r.RequestKey] = r.State
		}
		gomega.Expect(states["l2"]).To(gomega.Equal("granted"))
		gomega.Expect(states["l3"]).To(gomega.Equal("granted"))
		v.Cursor = v1.NextCursor
		v2, err := f.ledger.LocksQueryPage(v)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(v2.Requests)).To(gomega.Equal([]string{"l3", "a1"}))
		gomega.Expect(v2.More).To(gomega.BeTrue())
		v.Cursor = v2.NextCursor
		v3, err := f.ledger.LocksQueryPage(v)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(v3.Requests)).To(gomega.Equal([]string{"l5", "l6"}))
		raw := marshalString(v3)
		gomega.Expect(raw).NotTo(gomega.ContainSubstring(`"more"`))
		gomega.Expect(raw).NotTo(gomega.ContainSubstring(`"next_cursor"`))
		vr.Cursor = vr1.NextCursor
		vr2, err := f.ledger.LocksQueryPage(vr)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(vr2.Requests)).To(gomega.Equal([]string{"l3", "l5"}))
		gomega.Expect(vr2.More).To(gomega.BeTrue())
		vr.Cursor = vr2.NextCursor
		vr3, err := f.ledger.LocksQueryPage(vr)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(vr3.Requests)).To(gomega.Equal([]string{"l6"}))
		fresh, _ := walkLocks(f.ledger, LocksQuery{Active: true, Limit: 2})
		gomega.Expect(legacyLockKeys(fresh)).To(gomega.Equal([]string{"l2", "l3", "a1", "l5", "l6", "l7"}))
	})

	ginkgo.It("returns an exact empty tail when the last current entries end between pages", func() {
		f := newObserverFixture(1, "local-a")
		observerAdmit(f.l, "k1", "local-a", nil)
		observerAdmit(f.l, "k2", "local-a", nil)
		first, err := f.l.JobsPage(JobsQuery{Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyJobIDs(first.Jobs)).To(gomega.Equal([]string{"k1"}))
		gomega.Expect(first.More).To(gomega.BeTrue())
		observerCancel(f.l, "k2")
		tail, err := f.l.JobsPage(JobsQuery{Active: true, Limit: 1, Cursor: first.NextCursor})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marshalString(tail)).To(gomega.Equal(`{"jobs":[],"more":false}`))
		attributedTail, err := f.l.AttributedJobsPage(JobsQuery{Active: true, Limit: 1, Cursor: first.NextCursor})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(marshalString(attributedTail)).To(gomega.Equal(`{"jobs":[],"more":false}`))

		locks := newLockFixture()
		observerAcquire(locks, "review", "m1", nil)
		m2 := observerAcquire(locks, "review", "m2", nil)
		lockFirst, err := locks.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(legacyLockKeys(lockFirst.Requests)).To(gomega.Equal([]string{"m1"}))
		_, err = locks.ledger.CancelLock(m2.Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		lockTail, err := locks.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 1, Cursor: lockFirst.NextCursor})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		attributedLockTail, err := locks.ledger.AttributedLocksPage(LocksQuery{Active: true, Limit: 1, Cursor: lockFirst.NextCursor})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, raw := range []string{marshalString(lockTail), marshalString(attributedLockTail)} {
			gomega.Expect(raw).To(gomega.ContainSubstring(`"requests":[]`))
			gomega.Expect(raw).NotTo(gomega.ContainSubstring(`"more"`))
			gomega.Expect(raw).NotTo(gomega.ContainSubstring(`"next_cursor"`))
		}
	})

	ginkgo.It("pages current entries over a long ended history through the partial indexes (R-12)", func() {
		f := newLockFixture()
		observerResources(f.ledger, "local-a", "local-p")
		observerAuxLock(f)
		observerAdmit(f.ledger, "template", "local-a", nil)
		observerCancel(f.ledger, "template")
		holder := observerAcquire(f, "review", "template-holder", nil)
		template := observerAcquire(f, "review", "template-request", nil)
		_, err := f.ledger.CancelLock(template.Current.RequestID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.ledger.ReleaseLock(holder.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var grant sql.NullString
		gomega.Expect(f.db.QueryRow(`SELECT grant_id FROM managed_lock_requests WHERE request_id=?`, template.Current.RequestID).Scan(&grant)).To(gomega.Succeed())
		gomega.Expect(grant.Valid).To(gomega.BeFalse())

		const half = 5000
		firstJobBase := cloneJobHistory(f.db, "template", half)
		cloneLockHistory(f.db, template.Current.RequestID, half)
		observerAdmit(f.ledger, "q", "local-a", nil)
		observerAdmit(f.ledger, "r", "local-p", nil)
		observerReserve(f.ledger, "r")
		observerAcquire(f, "review", "g", nil)
		observerAcquire(f, "review", "w", nil)
		lastJobBase := cloneJobHistory(f.db, "template", half)
		cloneLockHistory(f.db, template.Current.RequestID, half)
		for _, job := range [][2]string{{"s1", "local-a"}, {"s2", "local-a"}, {"s3", "local-p"}} {
			observerAdmit(f.ledger, job[0], job[1], nil)
		}
		observerAcquire(f, "review", "w2", nil)
		observerAcquire(f, "review", "w3", nil)
		observerAcquire(f, "aux", "x", nil)

		// Fixture self-check before any assertion or timing.
		for _, id := range []string{fmt.Sprintf("hist-%06d", firstJobBase+1), fmt.Sprintf("hist-%06d", lastJobBase+half)} {
			snapshot, err := f.ledger.Snapshot(id)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), id)
			gomega.Expect(snapshot.JobState).To(gomega.Equal("finished"), id)
		}
		_, err = f.ledger.JobsPage(JobsQuery{Limit: 100})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		history := 2 * half
		unfilteredStart := time.Now()
		var last int64
		pages, rows := 0, 0
		cursor := ""
		for {
			page, err := f.ledger.LocksPage("", cursor, 100)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			pages++
			gomega.Expect(pages).To(gomega.BeNumerically("<=", history/100+2))
			for _, r := range page.Requests {
				gomega.Expect(r.Sequence).To(gomega.BeNumerically(">", last))
				last = r.Sequence
				rows++
			}
			if !page.More {
				break
			}
			cursor = page.NextCursor
		}
		unfilteredLocks := time.Since(unfilteredStart)
		gomega.Expect(rows).To(gomega.Equal(history + 2 + 5))

		activeStart := time.Now()
		jobs, jobPages := walkActiveJobs(f.ledger, JobsQuery{Active: true, Limit: 2})
		activeJobs := time.Since(activeStart)
		gomega.Expect(jobs).To(gomega.Equal([]string{"q", "r", "s1", "s2", "s3"}))
		gomega.Expect(jobPages).To(gomega.Equal(3))
		jobs, _ = walkActiveJobs(f.ledger, JobsQuery{Active: true, Resource: "local-a", Limit: 2})
		gomega.Expect(jobs).To(gomega.Equal([]string{"q", "s1", "s2"}))
		activeStart = time.Now()
		locks, lockPages := walkLocks(f.ledger, LocksQuery{Active: true, Limit: 2})
		activeLocks := time.Since(activeStart)
		gomega.Expect(legacyLockKeys(locks)).To(gomega.Equal([]string{"g", "w", "w2", "w3", "x"}))
		gomega.Expect(lockPages).To(gomega.Equal(3))
		locks, _ = walkLocks(f.ledger, LocksQuery{Active: true, LockID: "review", Limit: 2})
		gomega.Expect(legacyLockKeys(locks)).To(gomega.Equal([]string{"g", "w", "w2", "w3"}))
		unfilteredStart = time.Now()
		all, _ := walkActiveJobs(f.ledger, JobsQuery{Limit: 100})
		unfilteredJobs := time.Since(unfilteredStart)
		gomega.Expect(all).To(gomega.HaveLen(history + 1 + 5))

		page, err := f.ledger.JobsPage(JobsQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, e := range page.Jobs {
			if e.Receipt.JobState != "queued" {
				continue
			}
			var sequence, legacyPosition int64
			gomega.Expect(f.db.QueryRow(`SELECT sequence FROM managed_admissions WHERE job_id=?`, e.Receipt.JobID).Scan(&sequence)).To(gomega.Succeed())
			gomega.Expect(f.db.QueryRow(legacyQueuePositionQuery, e.Receipt.ResourceID, sequence).Scan(&legacyPosition)).To(gomega.Succeed())
			gomega.Expect(e.QueuePosition).To(gomega.Equal(legacyPosition), e.Receipt.JobID)
		}

		for _, phase := range []string{"before ANALYZE", "after ANALYZE"} {
			if phase == "after ANALYZE" {
				_, err = f.db.Exec(`ANALYZE`)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
			}
			jobLines := explainLines(f.db, activeJobsPageQuery, 0, 1<<40, "", "", 3)
			expectJobIndexPlan(jobLines)
			positionLines := explainLines(f.db, queuePositionQuery, "local-a", 1<<40)
			expectJobIndexPlan(positionLines)
			lockLines := explainLines(f.db, activeLocksPageQuery+` LIMIT ?`, 0, 1<<40, "", "", 3)
			expectLockIndexPlan(lockLines)
			fmt.Fprintf(ginkgo.GinkgoWriter, "EQP %s\nactiveJobsPageQuery:\n  %s\nqueuePositionQuery:\n  %s\nactiveLocksPageQuery:\n  %s\n", phase,
				strings.Join(jobLines, "\n  "), strings.Join(positionLines, "\n  "), strings.Join(lockLines, "\n  "))
		}
		fmt.Fprintf(ginkgo.GinkgoWriter, "history: %d ended Jobs and %d ended lock requests; active Jobs walk %s (%d pages), active locks walk %s (%d pages), unfiltered Jobs walk %s, unfiltered locks walk %s (%d pages)\n",
			history+1, history+2, activeJobs, jobPages, activeLocks, lockPages, unfilteredJobs, unfilteredLocks, pages)
	})

	ginkgo.It("computes queue positions through the index exactly as the legacy statement", func() {
		f := newObserverFixture(2, "local-a", "local-b")
		for _, job := range [][2]string{{"a1", "local-a"}, {"a2", "local-a"}, {"b1", "local-b"}, {"a3", "local-a"}, {"b2", "local-b"}, {"a4", "local-a"}, {"b3", "local-b"}} {
			observerAdmit(f.l, job[0], job[1], nil)
		}
		observerCancel(f.l, "a2")
		observerReserve(f.l, "b1")
		observerCancel(f.l, "b2")
		rows, err := f.db.Query(`SELECT j.id,j.resource_id,a.sequence FROM managed_jobs j JOIN managed_admissions a ON a.job_id=j.id WHERE j.state='queued'`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		type queued struct {
			id, resource string
			sequence     int64
		}
		var entries []queued
		for rows.Next() {
			var q queued
			gomega.Expect(rows.Scan(&q.id, &q.resource, &q.sequence)).To(gomega.Succeed())
			entries = append(entries, q)
		}
		gomega.Expect(rows.Err()).To(gomega.Succeed())
		rows.Close()
		gomega.Expect(entries).To(gomega.HaveLen(4))
		for _, q := range entries {
			var legacy, indexed int64
			gomega.Expect(f.db.QueryRow(legacyQueuePositionQuery, q.resource, q.sequence).Scan(&legacy)).To(gomega.Succeed())
			gomega.Expect(f.db.QueryRow(queuePositionQuery, q.resource, q.sequence).Scan(&indexed)).To(gomega.Succeed())
			gomega.Expect(indexed).To(gomega.Equal(legacy), q.id)
		}
	})

	ginkgo.It("measures the page budget on the projected entry at the real 3 MiB bound", func() {
		f := newObserverFixture(1, "local-a")
		refs := make([]string, MaxContextRefs)
		for i := range refs {
			refs[i] = maximalContextRef(i)
		}
		var ids []string
		for i := range 100 {
			id := fmt.Sprintf("bound-%03d", i)
			observerAdmit(f.l, id, "local-a", refs)
			observerCancel(f.l, id)
			ids = append(ids, id)
		}
		base, err := f.l.JobsPage(JobsQuery{Limit: 1})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		baseSize := sum(entrySizes(base.Jobs))
		artifact := len(marshalString(ResultArtifact{Path: "artifacts/a0000.bin", SizeBytes: 1, SHA256: strings.Repeat("ab", 32)})) + 1
		k := (30*1024 - baseSize) / artifact
		for _, id := range ids {
			inflateResult(f.db, id, k)
		}
		legacy, err := f.l.JobsPage(JobsQuery{Limit: 100})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		first, err := f.l.AttributedJobsPage(JobsQuery{Limit: 100})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(first.More).To(gomega.BeTrue())
		gomega.Expect(first.NextCursor).NotTo(gomega.BeEmpty())
		second, err := f.l.AttributedJobsPage(JobsQuery{Limit: 100, Cursor: first.NextCursor})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		legacySizes := entrySizes(legacy.Jobs)
		attributedSizes := append(entrySizes(first.Jobs), entrySizes(second.Jobs)...)
		// Fixture self-check: only the projected entries cross the budget.
		gomega.Expect(legacy.Jobs).To(gomega.HaveLen(100))
		gomega.Expect(sum(legacySizes)).To(gomega.BeNumerically("<=", maxJobsPageBytes), "k=%d", k)
		gomega.Expect(sum(attributedSizes)).To(gomega.BeNumerically(">", maxJobsPageBytes), "k=%d", k)
		gomega.Expect(legacy.More).To(gomega.BeFalse())
		gomega.Expect(legacy.NextCursor).To(gomega.BeEmpty())
		n := len(first.Jobs)
		gomega.Expect(n).To(gomega.BeNumerically("<", 100))
		gomega.Expect(sum(attributedSizes[:n])).To(gomega.BeNumerically("<=", maxJobsPageBytes))
		gomega.Expect(sum(attributedSizes[:n+1])).To(gomega.BeNumerically(">", maxJobsPageBytes))
		gomega.Expect(second.Jobs).To(gomega.HaveLen(100 - n))
		gomega.Expect(second.More).To(gomega.BeFalse())
		gomega.Expect(append(attributedJobIDs(first.Jobs), attributedJobIDs(second.Jobs)...)).To(gomega.Equal(legacyJobIDs(legacy.Jobs)))
		fmt.Fprintf(ginkgo.GinkgoWriter, "bounds: k=%d artifacts; legacy page %d bytes in 100 entries; attributed pages %d + %d entries (%d bytes total)\n", k, sum(legacySizes), n, 100-n, sum(attributedSizes))

		locks := newLockFixture()
		for i := range 100 {
			observerAcquire(locks, "review", fmt.Sprintf("bound-%03d", i), refs)
		}
		page, err := locks.ledger.AttributedLocksPage(LocksQuery{LockID: "review", Limit: 100})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(page.Requests).To(gomega.HaveLen(100))
		envelope := marshalString(map[string]any{"schema": "haepari.envelope/v1", "operation": "locks.list", "ok": true, "data": page})
		gomega.Expect(len(envelope) + 1).To(gomega.BeNumerically("<=", MaxEnvelopeBytes))
	})

	ginkgo.It("reports corrupt stored refs or suite as storage uncertainty and keeps legacy reads working", func() {
		f := newObserverFixture(1, "local-a")
		observerAdmit(f.l, "job-1", "local-a", []string{refA})
		observerAdmit(f.l, "job-2", "local-a", []string{refB})
		expectStorageError := func(err error) {
			gomega.Expect(err).To(gomega.HaveOccurred())
			gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeFalse(), err.Error())
			gomega.Expect(errors.Is(err, ErrNotFound)).To(gomega.BeFalse(), err.Error())
		}
		_, err := f.db.Exec(`UPDATE managed_context_refs SET refs_json=CAST('[' AS BLOB) WHERE owner_kind='job' AND owner_id='job-1'`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.l.AttributedJobsPage(JobsQuery{Limit: 10})
		expectStorageError(err)
		_, _, err = f.l.JobAttribution("job-1")
		expectStorageError(err)
		_, err = f.l.JobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		// Remove job-1's refs row so the page below fails only on job-2's suite.
		_, err = f.db.Exec(`DELETE FROM managed_context_refs WHERE owner_kind='job' AND owner_id='job-1'`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		for _, expr := range []string{`json_set(spec_json,'$.suite',12)`, `json_set(spec_json,'$.suite',json('null'))`, `json_set(spec_json,'$.suite','')`} {
			_, err = f.db.Exec(`UPDATE managed_admissions SET spec_json=CAST(` + expr + ` AS BLOB) WHERE job_id='job-2'`)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), expr)
			_, _, err = f.l.JobAttribution("job-2")
			expectStorageError(err)
			_, err = f.l.AttributedJobsPage(JobsQuery{Limit: 10, Active: true})
			expectStorageError(err)
			_, err = f.l.JobsPage(JobsQuery{Limit: 10})
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), expr)
		}

		locks := newLockFixture()
		r := observerAcquire(locks, "review", "r1", []string{refA})
		_, err = locks.db.Exec(`UPDATE managed_context_refs SET refs_json=CAST('[' AS BLOB) WHERE owner_kind='lock' AND owner_id=?`, r.Current.RequestID)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = locks.ledger.AttributedLocksPage(LocksQuery{Limit: 10})
		expectStorageError(err)
		_, err = locks.ledger.LocksPage("", "", 10)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = locks.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	})

	ginkgo.It("never commits or broadcasts from a read (R-4)", func() {
		f := newObserverFixture(1, "local-a")
		observerAdmit(f.l, "job-1", "local-a", []string{refA})
		commits := contextRefsCommits(f.l)
		changes := f.l.Changes()
		_, err := f.l.JobsPage(JobsQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = f.l.JobAttribution("job-1")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		locks := newLockFixture()
		observerAcquire(locks, "review", "r1", []string{refA})
		lockCommits := contextRefsCommits(locks.ledger)
		lockChanges := locks.ledger.Changes()
		_, err = locks.ledger.LocksQueryPage(LocksQuery{Active: true, Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = locks.ledger.AttributedLocksPage(LocksQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect(lockCommits.Load()).To(gomega.BeZero())
		for _, ch := range []<-chan struct{}{changes, lockChanges} {
			select {
			case <-ch:
				ginkgo.Fail("an observer read broadcast a change")
			default:
			}
		}
	})

	ginkgo.It("returns suite and no refs for records created before the schema-14 migration", func() {
		t := ginkgo.GinkgoT()
		path := filepath.Join(t.TempDir(), "historical.sqlite")
		db, l := openLedger(t, path, 1)
		_, err := l.BindInstallation("installation-x")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		observerResources(l, "local-a")
		gomega.Expect(l.RegisterOnlyLocal([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))).To(gomega.Succeed())
		_, err = l.Admit(encode(t, validJob()), digest, "old-key", "old-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "old-lock", Holder: "holder"}, "installation-x", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		contextRefsV13(db)
		gomega.Expect(db.Close()).To(gomega.Succeed())
		db, l = openLedger(t, path, 1)
		defer db.Close()
		var version int
		gomega.Expect(db.QueryRow(`PRAGMA user_version`).Scan(&version)).To(gomega.Succeed())
		gomega.Expect(version).To(gomega.Equal(14))
		jobs, err := l.AttributedJobsPage(JobsQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(jobs.Jobs).To(gomega.HaveLen(1))
		gomega.Expect(jobs.Jobs[0].Suite).To(gomega.Equal("build"))
		gomega.Expect(rawRows(jobs, "jobs")[0]).NotTo(gomega.HaveKey("context_refs"))
		locks, err := l.AttributedLocksPage(LocksQuery{Limit: 10})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(locks.Requests).To(gomega.HaveLen(1))
		gomega.Expect(rawRows(locks, "requests")[0]).NotTo(gomega.HaveKey("context_refs"))
	})
})
