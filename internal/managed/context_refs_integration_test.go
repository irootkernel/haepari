//go:build integration

package managed

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/irootkernel/haepari/internal/store/sqlite"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// Golden identity digests captured on the base tree (d3ab478) before TASK-047
// changed any file. An attributed create must store these same literals.
const (
	goldenCanonicalDigest = "9ab72db995cdda23425e1b4ebebe304788fafd67ae9f28e4d725f0df34b26431"
	goldenLockDigest      = "0645a4da317f16d6740ac3c589e72709812ee40e44e40c18e14648ba2c5d114d"
)

const (
	refA = "aq:git:repo:aaa"
	refB = "aq:git:repo:bbb"
	refC = "aq:git:repo:ccc"
)

const contextRefsSchemaQuery = `SELECT COALESCE(group_concat(type||':'||name||':'||COALESCE(sql,''), char(10)), '') FROM (SELECT type,name,sql FROM sqlite_schema ORDER BY type,name)`

func contextRefsRow(db *sql.DB, kind, id string) (string, bool) {
	var raw string
	err := db.QueryRow(`SELECT CAST(refs_json AS TEXT) FROM managed_context_refs WHERE owner_kind=? AND owner_id=?`, kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return raw, true
}

func contextRefsCount(db *sql.DB, table string) int {
	return countQuery(db, "SELECT COUNT(*) FROM "+table)
}

func contextRefsCommits(l *Ledger) *atomic.Int64 {
	var commits atomic.Int64
	l.transactionBoundary = func(stage string) {
		if stage == "after_commit" {
			commits.Add(1)
		}
	}
	return &commits
}

// contextRefsTableHex prints every row of a table as hex, ordered by all columns.
func contextRefsTableHex(db *sql.DB, table string) string {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	var columns []string
	for rows.Next() {
		var name string
		gomega.Expect(rows.Scan(&name)).To(gomega.Succeed())
		columns = append(columns, `hex("`+name+`")`)
	}
	gomega.Expect(rows.Err()).To(gomega.Succeed())
	rows.Close()
	gomega.Expect(columns).NotTo(gomega.BeEmpty(), table)
	var out string
	query := `SELECT COALESCE(group_concat(r, char(10)), '') FROM (SELECT ` + strings.Join(columns, `||'|'||`) + ` AS r FROM "` + table + `" ORDER BY r)`
	gomega.Expect(db.QueryRow(query).Scan(&out)).To(gomega.Succeed())
	return out
}

func contextRefsTables(db *sql.DB) []string {
	rows, err := db.Query(`SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name`)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		gomega.Expect(rows.Scan(&name)).To(gomega.Succeed())
		names = append(names, name)
	}
	gomega.Expect(rows.Err()).To(gomega.Succeed())
	return names
}

func contextRefsObjectSQL(db *sql.DB) map[string]string {
	out := map[string]string{}
	for _, name := range []string{"managed_context_refs", "managed_jobs_unfinished", "managed_lock_requests_active"} {
		var text string
		gomega.Expect(db.QueryRow(`SELECT sql FROM sqlite_schema WHERE name=?`, name).Scan(&text)).To(gomega.Succeed(), name)
		out[name] = text
	}
	return out
}

// contextRefsV13 lowers a current store to the faithful schema-13 layout.
func contextRefsV13(db *sql.DB) {
	_, err := db.Exec(`DROP INDEX managed_jobs_unfinished; DROP INDEX managed_lock_requests_active; DROP TABLE managed_context_refs; DELETE FROM schema_migrations WHERE version=14; PRAGMA user_version=13`)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}

func contextRefsAdmit(l *Ledger, data []byte, key, jobID string, refs []string) (Receipt, error) {
	return l.AdmitWithContextRefs(data, digest, "", nil, key, jobID, "", nil, refs)
}

func contextRefsAcquire(f *lockFixture, key, holder string, refs []string) (LockReply, error) {
	return f.ledger.AcquireLockWithContextRefs(LockAcquireRequest{LockID: "review", RequestKey: key, Holder: holder}, refs, "installation-lock-test", nil)
}

func contextRefsNormalizedLock(raw []byte, r LockRequest) string {
	text := strings.ReplaceAll(string(raw), r.RequestID, "<request>")
	if r.GrantID != "" {
		text = strings.ReplaceAll(text, r.GrantID, "<grant>")
	}
	return text
}

func contextRefsJobFixture() (*sql.DB, *Ledger, string) {
	t := ginkgo.GinkgoT()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, l := openLedger(t, path, 1)
	t.Cleanup(func() { db.Close() })
	gomega.Expect(l.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
	return db, l, path
}

var _ = ginkgo.Describe("ContextRefsAdmissions", ginkgo.Label("integration"), func() {
	ginkgo.It("stores refs beside the admission and nowhere in its identity", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		receipt, err := contextRefsAdmit(l, encode(t, validJob()), "stored-key", "stored-job", []string{refA, refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		row, ok := contextRefsRow(db, "job", "stored-job")
		gomega.Expect(ok).To(gomega.BeTrue())
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		for _, query := range []string{
			`SELECT CAST(spec_json AS TEXT) FROM managed_jobs WHERE id='stored-job'`,
			`SELECT CAST(spec_json AS TEXT)||CAST(identity_json AS TEXT) FROM managed_admissions WHERE job_id='stored-job'`,
			`SELECT group_concat(CAST(payload_json AS TEXT)) FROM managed_events WHERE job_id='stored-job'`,
		} {
			var text string
			gomega.Expect(db.QueryRow(query).Scan(&text)).To(gomega.Succeed())
			gomega.Expect(text).NotTo(gomega.ContainSubstring("aq:git"), query)
			gomega.Expect(text).NotTo(gomega.ContainSubstring("context_refs"), query)
		}
		gomega.Expect(string(encode(t, receipt))).NotTo(gomega.ContainSubstring("aq:git"))
		refs, err := contextRefsTx(db, "job", "stored-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.Equal([]string{refA, refB}))
		refs, err = contextRefsTx(db, "job", "missing-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(refs).To(gomega.BeNil())
	})

	ginkgo.It("keeps the golden identity digests with and without refs", func() {
		t := ginkgo.GinkgoT()
		canonical, err := CanonicalDigest(validJob(), digest)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(canonical).To(gomega.Equal(goldenCanonicalDigest))
		for _, refs := range [][]string{nil, {refA, refB}} {
			db, l, _ := contextRefsJobFixture()
			_, err := contextRefsAdmit(l, encode(t, validJob()), "golden-key", "golden-job", refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			var submitted, sealed, jobDigest string
			gomega.Expect(db.QueryRow(`SELECT submitted_digest,sealed_digest FROM managed_admissions WHERE request_key='golden-key'`).Scan(&submitted, &sealed)).To(gomega.Succeed())
			gomega.Expect(db.QueryRow(`SELECT submitted_digest FROM managed_jobs WHERE id='golden-job'`).Scan(&jobDigest)).To(gomega.Succeed())
			gomega.Expect([]string{submitted, jobDigest, sealed}).To(gomega.Equal([]string{goldenCanonicalDigest, goldenCanonicalDigest, digest}))
		}
	})

	ginkgo.It("keeps the first value, or its absence, on replay", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		original, err := contextRefsAdmit(l, data, "first-key", "first-job", []string{refA, refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		events, mutations := contextRefsCount(db, "managed_events"), contextRefsCount(db, "managed_mutations")
		for _, refs := range [][]string{{refC}, nil, {refB, refA}} {
			replay, err := contextRefsAdmit(l, data, "first-key", "unused-job", refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(replay).To(gomega.Equal(original))
		}
		gomega.Expect(contextRefsCount(db, "managed_jobs")).To(gomega.Equal(1))
		gomega.Expect(contextRefsCount(db, "managed_events")).To(gomega.Equal(events))
		gomega.Expect(contextRefsCount(db, "managed_mutations")).To(gomega.Equal(mutations))
		row, _ := contextRefsRow(db, "job", "first-job")
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))

		absent, err := contextRefsAdmit(l, data, "absent-key", "absent-job", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		replay, err := contextRefsAdmit(l, data, "absent-key", "unused-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay).To(gomega.Equal(absent))
		_, ok := contextRefsRow(db, "job", "absent-job")
		gomega.Expect(ok).To(gomega.BeFalse())

		changed := validJob()
		changed.Suite = "changed"
		_, err = contextRefsAdmit(l, encode(t, changed), "first-key", "unused-job", []string{refA, refB})
		gomega.Expect(errors.Is(err, ErrConflict)).To(gomega.BeTrue())
		gomega.Expect(contextRefsCount(db, "managed_context_refs")).To(gomega.Equal(1))
	})

	ginkgo.It("refuses malformed refs on an existing key instead of replaying", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		original, err := contextRefsAdmit(l, data, "known-key", "known-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		events := contextRefsCount(db, "managed_events")
		for _, refs := range [][]string{{}, {refA, refA}, {"aq:Git:repo:x"}, {"/Users/x/.git"}} {
			_, err := contextRefsAdmit(l, data, "known-key", "unused-job", refs)
			gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue(), fmt.Sprint(refs))
		}
		gomega.Expect(contextRefsCount(db, "managed_events")).To(gomega.Equal(events))
		row, _ := contextRefsRow(db, "job", "known-job")
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa"]`))
		replay, err := contextRefsAdmit(l, data, "known-key", "unused-job", []string{refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay).To(gomega.Equal(original))
	})

	ginkgo.It("validates refs before any effect on a new key", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		commits := contextRefsCommits(l)
		_, err := contextRefsAdmit(l, data, "new-key", "new-job", []string{refA, "bad"})
		gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue())
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		for _, table := range []string{"managed_jobs", "managed_admissions", "managed_events", "managed_context_refs"} {
			gomega.Expect(contextRefsCount(db, table)).To(gomega.BeZero(), table)
		}
		_, err = contextRefsAdmit(l, data, "new-key", "new-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.Equal(int64(1)))
	})

	ginkgo.It("returns the original tombstone receipt after a purge without touching the refs row", func() {
		t := ginkgo.GinkgoT()
		path := filepath.Join(t.TempDir(), "state.sqlite")
		db, l := openLedger(t, path, 1)
		gomega.Expect(l.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
		data := encode(t, validJob())
		admitted, err := contextRefsAdmit(l, data, "retained-key", "retained-job", []string{refA, refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.CancelQueued(admitted.JobID, 1, "end-retained")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(l.RetainAdmissionTombstone(admitted.JobID)).To(gomega.Succeed())
		for _, table := range []string{"managed_job_inputs", "managed_runs", "managed_events", "managed_event_owners", "managed_event_progress", "managed_job_bounds", "managed_jobs"} {
			_, err := db.Exec("DELETE FROM " + table)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		}
		gomega.Expect(db.Close()).To(gomega.Succeed())
		db, l = openLedger(t, path, 1)
		defer db.Close()
		saved, err := l.Request("retained-key")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		replay, err := contextRefsAdmit(l, data, "retained-key", "unused-job", []string{refC})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay).To(gomega.Equal(saved.Receipt))
		gomega.Expect(replay.JobID).To(gomega.Equal(admitted.JobID))
		gomega.Expect(replay.Admission).To(gomega.Equal(admitted.Admission))
		gomega.Expect(replay.ResultStatus).To(gomega.Equal("unavailable"))
		row, _ := contextRefsRow(db, "job", admitted.JobID)
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		gomega.Expect(contextRefsCount(db, "managed_context_refs")).To(gomega.Equal(1))
	})

	ginkgo.It("stores one row for the winner of a same-key race", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		start := make(chan struct{})
		receipts := make([]Receipt, 8)
		errs := make([]error, 8)
		var group sync.WaitGroup
		for i := range receipts {
			group.Add(1)
			go func(i int) {
				defer group.Done()
				<-start
				receipts[i], errs[i] = contextRefsAdmit(l, data, "race-key", fmt.Sprintf("race-%d", i), []string{fmt.Sprintf("aq:git:repo:r%d", i)})
			}(i)
		}
		close(start)
		group.Wait()
		for i := range receipts {
			gomega.Expect(errs[i]).NotTo(gomega.HaveOccurred())
			gomega.Expect(receipts[i]).To(gomega.Equal(receipts[0]))
		}
		var winner int
		_, err := fmt.Sscanf(receipts[0].JobID, "race-%d", &winner)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(contextRefsCount(db, "managed_jobs")).To(gomega.Equal(1))
		gomega.Expect(contextRefsCount(db, "managed_context_refs")).To(gomega.Equal(1))
		row, _ := contextRefsRow(db, "job", receipts[0].JobID)
		gomega.Expect(row).To(gomega.Equal(fmt.Sprintf(`["aq:git:repo:r%d"]`, winner)))
	})

	ginkgo.It("leaves FIFO order unchanged by refs", func() {
		t := ginkgo.GinkgoT()
		_, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		for i, refs := range [][]string{nil, {refA}, nil} {
			_, err := contextRefsAdmit(l, data, fmt.Sprintf("fifo-%d", i), fmt.Sprintf("fifo-job-%d", i), refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		}
		for i := 0; i < 3; i++ {
			next, err := l.NextQueued()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(next.Receipt.JobID).To(gomega.Equal(fmt.Sprintf("fifo-job-%d", i)))
			_, err = l.CancelQueued(next.Receipt.JobID, 1, fmt.Sprintf("fifo-cancel-%d", i))
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
		}
	})

	ginkgo.It("commits a refs row only through the creating transaction", func() {
		t := ginkgo.GinkgoT()
		db, l, _ := contextRefsJobFixture()
		data := encode(t, validJob())
		commits := contextRefsCommits(l)
		_, err := contextRefsAdmit(l, data, "twin-plain", "twin-plain-job", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Swap(0)).To(gomega.Equal(int64(1)))
		_, err = contextRefsAdmit(l, data, "twin-refs", "twin-refs-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Swap(0)).To(gomega.Equal(int64(1)))
		_, err = contextRefsAdmit(l, data, "twin-refs", "unused-job", []string{refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Swap(0)).To(gomega.BeZero())
		_, err = contextRefsAdmit(l, data, "twin-refs", "unused-job", []string{"bad"})
		gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue())
		gomega.Expect(commits.Swap(0)).To(gomega.BeZero())

		// A refs insert that fails rolls back the whole admission.
		_, err = db.Exec(`CREATE TRIGGER block_context_refs BEFORE INSERT ON managed_context_refs BEGIN SELECT RAISE(ABORT,'blocked'); END`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		jobs, admissions, events := contextRefsCount(db, "managed_jobs"), contextRefsCount(db, "managed_admissions"), contextRefsCount(db, "managed_events")
		_, err = contextRefsAdmit(l, data, "atomic-key", "atomic-job", []string{refA})
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect([]int{contextRefsCount(db, "managed_jobs"), contextRefsCount(db, "managed_admissions"), contextRefsCount(db, "managed_events")}).To(gomega.Equal([]int{jobs, admissions, events}))
		_, ok := contextRefsRow(db, "job", "atomic-job")
		gomega.Expect(ok).To(gomega.BeFalse())
		_, err = db.Exec(`DROP TRIGGER block_context_refs`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = contextRefsAdmit(l, data, "atomic-key", "atomic-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.Equal(int64(1)))
	})
})

var _ = ginkgo.Describe("ContextRefsLocks", ginkgo.Label("integration"), func() {
	ginkgo.It("keeps the lock digest and request bytes of an unattributed twin", func() {
		var digests, requests []string
		for _, refs := range [][]string{nil, {refA, refB}} {
			f := newLockFixture()
			reply, err := f.ledger.AcquireLockWithContextRefs(LockAcquireRequest{LockID: "review", RequestKey: "k", Holder: "h"}, refs, "installation-lock-test", nil)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			var stored string
			var raw []byte
			gomega.Expect(f.db.QueryRow(`SELECT digest,request_json FROM managed_lock_requests WHERE request_key='k'`).Scan(&stored, &raw)).To(gomega.Succeed())
			gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring("context_refs"))
			gomega.Expect(string(raw)).NotTo(gomega.ContainSubstring("aq:git"))
			digests = append(digests, stored)
			requests = append(requests, contextRefsNormalizedLock(raw, reply.Current))
			gomega.Expect(string(encode(ginkgo.GinkgoT(), reply))).NotTo(gomega.ContainSubstring("aq:git"))
		}
		gomega.Expect(digests).To(gomega.Equal([]string{goldenLockDigest, goldenLockDigest}))
		gomega.Expect(requests[1]).To(gomega.Equal(requests[0]))
	})

	ginkgo.It("keeps the first value, or its absence, on lock replay", func() {
		f := newLockFixture()
		twin := newLockFixture()
		granted, err := contextRefsAcquire(f, "granted-key", "owner", []string{refA, refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(granted.Current.State).To(gomega.Equal("granted"))
		twinGranted, err := contextRefsAcquire(twin, "granted-key", "owner", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		f.now = f.now.Add(1e9)
		twin.now = f.now
		for _, refs := range [][]string{{refC}, nil, {refB, refA}} {
			replay, err := contextRefsAcquire(f, "granted-key", "owner", refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(replay.Receipt).To(gomega.Equal(granted.Receipt))
			gomega.Expect(replay.Current.RequestID).To(gomega.Equal(granted.Current.RequestID))
			twinReplay, err := contextRefsAcquire(twin, "granted-key", "owner", nil)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(contextRefsNormalizedLock(encode(ginkgo.GinkgoT(), replay.Current), replay.Current)).To(gomega.Equal(contextRefsNormalizedLock(encode(ginkgo.GinkgoT(), twinReplay.Current), twinReplay.Current)))
		}
		_ = twinGranted
		row, _ := contextRefsRow(f.db, "lock", granted.Current.RequestID)
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))

		queued, err := contextRefsAcquire(f, "queued-key", "waiter", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(queued.Current.State).To(gomega.Equal("queued"))
		replay, err := contextRefsAcquire(f, "queued-key", "waiter", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay.Receipt).To(gomega.Equal(queued.Receipt))
		_, ok := contextRefsRow(f.db, "lock", queued.Current.RequestID)
		gomega.Expect(ok).To(gomega.BeFalse())

		_, err = contextRefsAcquire(f, "granted-key", "someone-else", []string{refA, refB})
		gomega.Expect(errors.Is(err, ErrConflict)).To(gomega.BeTrue())
		_, err = f.ledger.ReleaseLock(granted.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		released, err := contextRefsAcquire(f, "granted-key", "owner", []string{refC})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(released.Receipt).To(gomega.Equal(granted.Receipt))
		gomega.Expect(released.Current.State).To(gomega.Equal("released"))
		row, _ = contextRefsRow(f.db, "lock", granted.Current.RequestID)
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:aaa","aq:git:repo:bbb"]`))
		gomega.Expect(contextRefsCount(f.db, "managed_context_refs")).To(gomega.Equal(1))
	})

	ginkgo.It("refuses malformed refs on an existing lock key and before any lock effect", func() {
		f := newLockFixture()
		original, err := contextRefsAcquire(f, "known-key", "owner", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		commits := contextRefsCommits(f.ledger)
		for _, refs := range [][]string{{}, {refA, refA}, {"bad"}} {
			_, err := contextRefsAcquire(f, "known-key", "owner", refs)
			gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue(), fmt.Sprint(refs))
			_, err = contextRefsAcquire(f, "new-key", "waiter", refs)
			gomega.Expect(errors.Is(err, ErrInvalid)).To(gomega.BeTrue(), fmt.Sprint(refs))
		}
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect(contextRefsCount(f.db, "managed_lock_requests")).To(gomega.Equal(1))
		replay, err := contextRefsAcquire(f, "known-key", "owner", []string{refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay.Receipt).To(gomega.Equal(original.Receipt))
		fresh, err := contextRefsAcquire(f, "new-key", "waiter", []string{refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		row, _ := contextRefsRow(f.db, "lock", fresh.Current.RequestID)
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:bbb"]`))
	})

	ginkgo.It("counts lock commits exactly as for unattributed requests", func() {
		f := newLockFixture()
		commits := contextRefsCommits(f.ledger)
		granted, err := contextRefsAcquire(f, "first", "owner", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Swap(0)).To(gomega.Equal(int64(1)))
		queued, err := contextRefsAcquire(f, "second", "waiter", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Swap(0)).To(gomega.Equal(int64(1)))
		for _, refs := range [][]string{nil, {refB}} {
			_, err = contextRefsAcquire(f, "first", "owner", refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(commits.Swap(0)).To(gomega.Equal(int64(1)), "granted replay renews")
			_, err = contextRefsAcquire(f, "second", "waiter", refs)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(commits.Swap(0)).To(gomega.BeZero(), "queued replay")
		}
		gomega.Expect(granted.Current.State).To(gomega.Equal("granted"))
		gomega.Expect(queued.Current.State).To(gomega.Equal("queued"))

		_, err = f.db.Exec(`CREATE TRIGGER block_context_refs BEFORE INSERT ON managed_context_refs BEGIN SELECT RAISE(ABORT,'blocked'); END`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = contextRefsAcquire(f, "atomic", "other", []string{refC})
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect(contextRefsCount(f.db, "managed_lock_requests")).To(gomega.Equal(2))
		_, err = f.db.Exec(`DROP TRIGGER block_context_refs`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		atomicReply, err := contextRefsAcquire(f, "atomic", "other", []string{refC})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(commits.Load()).To(gomega.Equal(int64(1)))
		row, _ := contextRefsRow(f.db, "lock", atomicReply.Current.RequestID)
		gomega.Expect(row).To(gomega.Equal(`["aq:git:repo:ccc"]`))
	})

	ginkgo.It("stores one row for the winner of a same-key lock race", func() {
		f := newLockFixture()
		start := make(chan struct{})
		replies := make([]LockReply, 8)
		errs := make([]error, 8)
		var group sync.WaitGroup
		for i := range replies {
			group.Add(1)
			go func(i int) {
				defer group.Done()
				<-start
				replies[i], errs[i] = contextRefsAcquire(f, "same", "owner", []string{fmt.Sprintf("aq:git:repo:r%d", i)})
			}(i)
		}
		close(start)
		group.Wait()
		for i := range replies {
			gomega.Expect(errs[i]).NotTo(gomega.HaveOccurred())
			gomega.Expect(replies[i].Receipt).To(gomega.Equal(replies[0].Receipt))
			gomega.Expect(replies[i].Current.RequestID).To(gomega.Equal(replies[0].Current.RequestID))
		}
		gomega.Expect(contextRefsCount(f.db, "managed_lock_requests")).To(gomega.Equal(1))
		gomega.Expect(contextRefsCount(f.db, "managed_context_refs")).To(gomega.Equal(1))
		row, _ := contextRefsRow(f.db, "lock", replies[0].Current.RequestID)
		gomega.Expect(row).To(gomega.MatchRegexp(`^\["aq:git:repo:r[0-7]"\]$`))
	})

	ginkgo.It("leaves lock FIFO and grant order unchanged by refs", func() {
		f := newLockFixture()
		first, err := contextRefsAcquire(f, "one", "owner-1", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		second, err := contextRefsAcquire(f, "two", "owner-2", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		third, err := contextRefsAcquire(f, "three", "owner-3", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect([]string{first.Current.State, second.Current.State, third.Current.State}).To(gomega.Equal([]string{"granted", "queued", "queued"}))
		_, err = f.ledger.ReleaseLock(first.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		states := map[string]string{}
		for _, r := range f.list().Requests {
			states[r.RequestID] = r.State
		}
		gomega.Expect(states).To(gomega.Equal(map[string]string{first.Current.RequestID: "released", second.Current.RequestID: "granted", third.Current.RequestID: "queued"}))
	})
})

var _ = ginkgo.Describe("ContextRefsMigration", ginkgo.Label("integration"), func() {
	ginkgo.It("migrates a faithful schema-13 store without inventing refs or changing rows", func() {
		t := ginkgo.GinkgoT()
		freshDB, _ := openLedger(t, filepath.Join(t.TempDir(), "fresh.sqlite"), 1)
		freshSQL := contextRefsObjectSQL(freshDB)
		gomega.Expect(freshDB.Close()).To(gomega.Succeed())

		path := filepath.Join(t.TempDir(), "state.sqlite")
		db, l := openLedger(t, path, 1)
		_, err := l.BindInstallation("installation-lock-test")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(l.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
		gomega.Expect(l.RegisterOnlyLocal([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))).To(gomega.Succeed())
		data := encode(t, validJob())
		finished, err := l.Admit(data, digest, "finished-key", "finished-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.CancelQueued(finished.JobID, 1, "finish-it")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		retained, err := l.Admit(data, digest, "retained-key", "retained-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.CancelQueued(retained.JobID, 1, "retain-it")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(l.RetainAdmissionTombstone(retained.JobID)).To(gomega.Succeed())
		_, err = l.Admit(data, digest, "queued-key", "queued-job")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		ended, err := l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "ended", Holder: "h"}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.ReleaseLock(ended.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "held", Holder: "h"}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "waiting", Holder: "w"}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		savedJob, err := l.Request("queued-key")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		contextRefsV13(db)

		before := map[string]string{}
		for _, table := range contextRefsTables(db) {
			before[table] = contextRefsTableHex(db, table)
		}
		var migrations13 string
		gomega.Expect(db.QueryRow(`SELECT group_concat(version||':'||identity) FROM (SELECT version,identity FROM schema_migrations ORDER BY version)`).Scan(&migrations13)).To(gomega.Succeed())
		gomega.Expect(db.Close()).To(gomega.Succeed())

		db, err = sqlite.Open(path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer db.Close()
		l, err = NewLedger(db, 1)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		l.UseLegacyFixtureBounds()
		var version int
		gomega.Expect(db.QueryRow(`PRAGMA user_version`).Scan(&version)).To(gomega.Succeed())
		gomega.Expect(version).To(gomega.Equal(14))
		var identity, migrations14 string
		gomega.Expect(db.QueryRow(`SELECT identity FROM schema_migrations WHERE version=14`).Scan(&identity)).To(gomega.Succeed())
		gomega.Expect(identity).To(gomega.Equal("context-refs-v14"))
		gomega.Expect(db.QueryRow(`SELECT group_concat(version||':'||identity) FROM (SELECT version,identity FROM schema_migrations WHERE version<=13 ORDER BY version)`).Scan(&migrations14)).To(gomega.Succeed())
		gomega.Expect(migrations14).To(gomega.Equal(migrations13))
		gomega.Expect(contextRefsObjectSQL(db)).To(gomega.Equal(freshSQL))
		gomega.Expect(contextRefsCount(db, "managed_context_refs")).To(gomega.BeZero())
		for table, rows := range before {
			if table == "schema_migrations" {
				continue
			}
			gomega.Expect(contextRefsTableHex(db, table)).To(gomega.Equal(rows), table)
		}
		replay, err := contextRefsAdmit(l, data, "queued-key", "unused-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(replay).To(gomega.Equal(savedJob.Receipt))
		lockReplay, err := l.AcquireLockWithContextRefs(LockAcquireRequest{LockID: "review", RequestKey: "ended", Holder: "h"}, []string{refA}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(lockReplay.Receipt).To(gomega.Equal(ended.Receipt))
		gomega.Expect(contextRefsCount(db, "managed_context_refs")).To(gomega.BeZero())
	})

	for _, corruption := range []string{"wrong-14", "missing-14", "future-15", "wrong-marker-before-migration-14", "lost-table-14", "preexisting-refs-at-13", "abort-trigger-14"} {
		corruption := corruption
		ginkgo.It("refuses "+corruption+" without partial schema changes", func() {
			t := ginkgo.GinkgoT()
			db, _ := openLedger(t, filepath.Join(t.TempDir(), "state.sqlite"), 1)
			defer db.Close()
			statements := map[string]string{
				"wrong-14":                         `UPDATE schema_migrations SET identity='unrecognized-refs-layout' WHERE version=14`,
				"missing-14":                       `DELETE FROM schema_migrations WHERE version=14`,
				"future-15":                        `PRAGMA user_version=15`,
				"wrong-marker-before-migration-14": `DROP INDEX managed_jobs_unfinished; DROP INDEX managed_lock_requests_active; DROP TABLE managed_context_refs; UPDATE schema_migrations SET identity='unrecognized-refs-layout' WHERE version=14; PRAGMA user_version=13`,
				"lost-table-14":                    `DROP TABLE managed_context_refs`,
				"preexisting-refs-at-13":           `DROP INDEX managed_jobs_unfinished; DROP INDEX managed_lock_requests_active; DELETE FROM schema_migrations WHERE version=14; INSERT INTO managed_context_refs VALUES('job','job-x','["aq:git:repo:x"]'); PRAGMA user_version=13`,
				"abort-trigger-14":                 `DROP INDEX managed_jobs_unfinished; DROP INDEX managed_lock_requests_active; DROP TABLE managed_context_refs; DELETE FROM schema_migrations WHERE version=14; PRAGMA user_version=13; CREATE TRIGGER block_schema14 BEFORE INSERT ON schema_migrations WHEN NEW.version=14 BEGIN SELECT RAISE(ABORT,'blocked'); END`,
			}
			_, err := db.Exec(statements[corruption])
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			read := func() (int, string, string) {
				var version int
				var migrations, schema string
				gomega.Expect(db.QueryRow(`PRAGMA user_version`).Scan(&version)).To(gomega.Succeed())
				gomega.Expect(db.QueryRow(`SELECT COALESCE(group_concat(version||':'||identity,'|'),'') FROM (SELECT version,identity FROM schema_migrations ORDER BY version)`).Scan(&migrations)).To(gomega.Succeed())
				gomega.Expect(db.QueryRow(contextRefsSchemaQuery).Scan(&schema)).To(gomega.Succeed())
				return version, migrations, schema
			}
			version, migrations, schema := read()
			refs := contextRefsTableHex(db, "schema_migrations")
			_, err = NewLedger(db, 1)
			gomega.Expect(err).To(gomega.HaveOccurred())
			if corruption == "future-15" {
				gomega.Expect(errors.Is(err, ErrUnsupported)).To(gomega.BeTrue())
			} else {
				gomega.Expect(errors.Is(err, ErrUnsupported)).To(gomega.BeFalse(), err.Error())
			}
			if corruption != "abort-trigger-14" && corruption != "future-15" {
				gomega.Expect(err.Error()).To(gomega.ContainSubstring("managed_context_refs"))
			}
			afterVersion, afterMigrations, afterSchema := read()
			gomega.Expect([]any{afterVersion, afterMigrations, afterSchema}).To(gomega.Equal([]any{version, migrations, schema}))
			gomega.Expect(contextRefsTableHex(db, "schema_migrations")).To(gomega.Equal(refs))
		})
	}

	ginkgo.It("re-ensures both partial indexes on a schema-14 store without changing data", func() {
		t := ginkgo.GinkgoT()
		path := filepath.Join(t.TempDir(), "state.sqlite")
		db, l := openLedger(t, path, 1)
		gomega.Expect(l.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
		_, err := contextRefsAdmit(l, encode(t, validJob()), "index-key", "index-job", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		want := contextRefsObjectSQL(db)
		_, err = db.Exec(`DROP INDEX managed_jobs_unfinished; DROP INDEX managed_lock_requests_active`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		before := map[string]string{}
		for _, table := range contextRefsTables(db) {
			before[table] = contextRefsTableHex(db, table)
		}
		gomega.Expect(db.Close()).To(gomega.Succeed())
		db, _ = openLedger(t, path, 1)
		defer db.Close()
		gomega.Expect(contextRefsObjectSQL(db)).To(gomega.Equal(want))
		for table, rows := range before {
			gomega.Expect(contextRefsTableHex(db, table)).To(gomega.Equal(rows), table)
		}
	})
})

var _ = ginkgo.Describe("ContextRefsRelocation", ginkgo.Label("integration"), func() {
	ginkgo.It("observes schema 14 with refs, still observes schema 13 and refuses unknown tables", func() {
		t := ginkgo.GinkgoT()
		f := newLockFixture()
		reply, err := contextRefsAcquire(f, "relocate", "owner", []string{refA})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.ledger.ReleaseLock(reply.Current.GrantID, false, "", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(f.ledger.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
		admitted, err := contextRefsAdmit(f.ledger, encode(t, validJob()), "relocate-key", "relocate-job", []string{refB})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.ledger.CancelQueued(admitted.JobID, 1, "relocate-cancel")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(contextRefsCount(f.db, "managed_context_refs")).To(gomega.Equal(2))
		observe := func() (string, string, error) {
			tx, err := f.db.Begin()
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			defer tx.Rollback()
			installation, observeErr := RelocationObservation(tx, t.TempDir())
			logical, err := sqlite.LogicalDigest(tx)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			return installation, logical, observeErr
		}
		installation, first, err := observe()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(installation).To(gomega.Equal("installation-lock-test"))
		_, err = f.db.Exec(`UPDATE managed_context_refs SET refs_json=CAST('["aq:git:repo:zzz"]' AS BLOB) WHERE owner_kind='lock'`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, changed, err := observe()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(changed).NotTo(gomega.Equal(first))

		contextRefsV13(f.db)
		_, _, err = observe()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = f.db.Exec(`CREATE TABLE managed_unknown(x)`)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, _, err = observe()
		gomega.Expect(errors.Is(err, ErrUnsupported)).To(gomega.BeTrue())
	})
})
