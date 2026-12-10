//go:build integration

package managed

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/irootkernel/haepari/internal/config"
	"github.com/irootkernel/haepari/internal/store/sqlite"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

func task049Marker(l *Ledger) ChangeMarker {
	m, _ := l.ChangeMarker()
	return m
}

func task049Closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// task049TableDigests hashes every table named in sqlite_schema, rows in
// rowid order, plus the schema itself.
func task049TableDigests(db *sql.DB) map[string]string {
	names := []string{}
	rows, err := db.Query(`SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name`)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	for rows.Next() {
		var name string
		gomega.Expect(rows.Scan(&name)).To(gomega.Succeed())
		names = append(names, name)
	}
	gomega.Expect(rows.Close()).To(gomega.Succeed())
	digests := map[string]string{"sqlite_schema": task049Digest(db, `SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name`)}
	for _, name := range names {
		digests[name] = task049Digest(db, `SELECT * FROM "`+name+`" ORDER BY rowid`)
	}
	return digests
}

func task049Digest(db *sql.DB, query string) string {
	rows, err := db.Query(query)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer rows.Close()
	columns, err := rows.Columns()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	sum := sha256.New()
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		gomega.Expect(rows.Scan(pointers...)).To(gomega.Succeed())
		for _, v := range values {
			if b, ok := v.([]byte); ok {
				v = hex.EncodeToString(b)
			}
			fmt.Fprintf(sum, "%T:%v\x1f", v, v)
		}
		sum.Write([]byte{0x1e})
	}
	gomega.Expect(rows.Err()).NotTo(gomega.HaveOccurred())
	return hex.EncodeToString(sum.Sum(nil))
}

type task049ObservationRow struct {
	ConfigRevision, ObservationRevision int64
	VMUUID, Power, EvidenceDigest       string
}

func task049Observation(db *sql.DB, id string) task049ObservationRow {
	var row task049ObservationRow
	gomega.Expect(db.QueryRow(`SELECT config_revision,vm_uuid,power,observation_revision,evidence_digest FROM managed_vm_observations WHERE resource_id=?`, id).
		Scan(&row.ConfigRevision, &row.VMUUID, &row.Power, &row.ObservationRevision, &row.EvidenceDigest)).To(gomega.Succeed())
	return row
}

func task049OtherObservations(db *sql.DB, id string) string {
	return task049Digest(db, `SELECT * FROM managed_vm_observations WHERE resource_id!='`+id+`' ORDER BY rowid`)
}

// task049ChangedColumns names the observation columns that differ.
func task049ChangedColumns(before, after task049ObservationRow) []string {
	var changed []string
	if before.ConfigRevision != after.ConfigRevision {
		changed = append(changed, "config_revision")
	}
	if before.VMUUID != after.VMUUID {
		changed = append(changed, "vm_uuid")
	}
	if before.Power != after.Power {
		changed = append(changed, "power")
	}
	if before.ObservationRevision != after.ObservationRevision {
		changed = append(changed, "observation_revision")
	}
	if before.EvidenceDigest != after.EvidenceDigest {
		changed = append(changed, "evidence_digest")
	}
	return changed
}

func task049VMSpec(id string, n int) ResourceSpec {
	r := validResource()
	r.ID = id
	r.Kind = "utm-macos"
	r.Capacity = 1
	r.Cleanup = nil
	r.Adapter.UTMCtl = "/Applications/UTM.app/Contents/MacOS/utmctl"
	r.VM = &VM{UTMVMUUID: fmt.Sprintf("%08d-1111-4111-8111-111111111111", n), MACAddress: fmt.Sprintf("aa:bb:cc:dd:ee:%02x", n), AddressDiscovery: "dhcp-lease-by-mac", GuestJobRoot: "/var/haepari/jobs"}
	r.Guest = &Guest{ConnectionReference: "ssh-isolated", KnownHostsReference: "key-isolated"}
	return r
}

var _ = ginkgo.Describe("Task049ChangeMarker", ginkgo.Label("integration"), func() {
	ginkgo.It("starts every ledger at generation 0 with a fresh epoch and reads nothing durable", func() {
		t := ginkgo.GinkgoT()
		path := filepath.Join(t.TempDir(), "marker.sqlite")
		db, l := openLedger(t, path, 1)
		first, ch := l.ChangeMarker()
		gomega.Expect(ValidChangeEpoch(first.Epoch)).To(gomega.BeTrue())
		gomega.Expect(first.Generation).To(gomega.BeZero())
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())
		before := task049TableDigests(db)
		for range 10 {
			m, again := l.ChangeMarker()
			gomega.Expect(m).To(gomega.Equal(first))
			gomega.Expect(again).To(gomega.Equal(ch))
		}
		gomega.Expect(task049TableDigests(db)).To(gomega.Equal(before))
		epochs := map[string]bool{first.Epoch: true}
		for range 63 {
			other, err := NewLedger(db, 1)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			m := task049Marker(other)
			gomega.Expect(m.Generation).To(gomega.BeZero())
			epochs[m.Epoch] = true
		}
		gomega.Expect(epochs).To(gomega.HaveLen(64))
		_, err := l.BindInstallation("installation-049")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(uint64(1)))
		gomega.Expect(db.Close()).To(gomega.Succeed())
		db, reopened := openLedger(t, path, 1)
		defer db.Close()
		m := task049Marker(reopened)
		gomega.Expect(m.Epoch).NotTo(gomega.Equal(first.Epoch))
		gomega.Expect(m.Generation).To(gomega.BeZero())
	})

	ginkgo.It("advances exactly once per successful counted commit and never without one", func() {
		t := ginkgo.GinkgoT()
		db, l := openLedger(t, filepath.Join(t.TempDir(), "counted.sqlite"), 2)
		defer db.Close()
		commits := contextRefsCommits(l)
		start, startCh := l.ChangeMarker()
		var job Receipt
		var grant LockReply
		steps := []struct {
			name string
			run  func() error
		}{
			{"register", func() error { return l.RegisterResource(encode(t, validResource())) }},
			{"bind", func() error { _, err := l.BindInstallation("installation-049"); return err }},
			{"lock-resource", func() error {
				return l.RegisterOnlyLocal([]byte(`{"schema":"haepari.resource/v1","id":"review","kind":"lock"}`))
			}},
			{"admit", func() error {
				var err error
				job, err = l.Admit(encode(t, validJob()), digest, "key-049", "job-049")
				return err
			}},
			{"cancel-queued", func() error { _, err := l.CancelQueued(job.JobID, job.JobRevision, "cancel-049"); return err }},
			{"acquire", func() error {
				var err error
				grant, err = l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "lock-049", Holder: "holder-049"}, "installation-049", nil)
				return err
			}},
			{"release", func() error { _, err := l.ReleaseLock(grant.Current.GrantID, false, "", nil); return err }},
			{"pause", func() error {
				_, err := l.SetAvailability(AvailabilityRequest{MutationKey: "pause-049", ResourceID: "local-a", ExpectedConfigRevision: 1, ExpectedAvailabilityRevision: 1, Reason: "operator"}, false)
				return err
			}},
		}
		for i, step := range steps {
			before, ch := l.ChangeMarker()
			commitsBefore := commits.Load()
			gomega.Expect(step.run()).To(gomega.Succeed(), step.name)
			after := task049Marker(l)
			gomega.Expect(after.Epoch).To(gomega.Equal(start.Epoch), step.name)
			gomega.Expect(after.Generation).To(gomega.Equal(before.Generation+1), step.name)
			gomega.Expect(commits.Load()-commitsBefore).To(gomega.Equal(int64(1)), step.name)
			gomega.Expect(task049Closed(ch)).To(gomega.BeTrue(), step.name)
			gomega.Expect(after.Generation-start.Generation).To(gomega.Equal(uint64(i+1)), step.name)
		}
		gomega.Expect(task049Closed(startCh)).To(gomega.BeTrue())

		before, ch := l.ChangeMarker()
		commitsBefore := commits.Load()
		gomega.Expect(l.RegisterResource(encode(t, validResource()))).NotTo(gomega.Succeed())
		_, err := l.Admit([]byte(`{"schema":"haepari.job/v1"`), digest, "key-bad", "job-bad")
		gomega.Expect(err).To(gomega.HaveOccurred())
		_, err = l.SetAvailability(AvailabilityRequest{MutationKey: "stale-049", ResourceID: "local-a", ExpectedConfigRevision: 1, ExpectedAvailabilityRevision: 99, Reason: "operator"}, true)
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Expect(task049Marker(l)).To(gomega.Equal(before))
		gomega.Expect(commits.Load()).To(gomega.Equal(commitsBefore))
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())

		// The pair is read atomically: one commit closes the channel and the
		// re-read sees exactly the next generation.
		m, open := l.ChangeMarker()
		gomega.Expect(task049Closed(open)).To(gomega.BeFalse())
		_, err = l.BindInstallation("installation-049")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(task049Closed(open)).To(gomega.BeTrue())
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(m.Generation + 1))
	})

	ginkgo.It("keeps the bypass commits and every read uncounted", func() {
		t := ginkgo.GinkgoT()
		f := newLockFixture()
		l := f.ledger
		gomega.Expect(l.RegisterResource(encode(t, validResource()))).To(gomega.Succeed())
		job, err := l.Admit(encode(t, validJob()), digest, "key-read-049", "job-read-049")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		grant := f.acquire("read-049")
		gomega.Expect(grant.Current.State).To(gomega.Equal("granted"))
		commits := contextRefsCommits(l)
		before, ch := l.ChangeMarker()

		doc := config.Defaults()
		accepted, err := l.CommitEffectiveConfig(doc, true)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		doc.Revision = accepted.Revision + 1
		_, err = l.CommitEffectiveConfig(doc, true)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		var high int64
		gomega.Expect(f.db.QueryRow(`SELECT highwater_ns FROM managed_lock_clock`).Scan(&high)).To(gomega.Succeed())
		f.now = f.now.Add(time.Second)
		gomega.Expect(l.SweepLocks()).To(gomega.Succeed())
		var advanced int64
		gomega.Expect(f.db.QueryRow(`SELECT highwater_ns FROM managed_lock_clock`).Scan(&advanced)).To(gomega.Succeed())
		gomega.Expect(advanced).To(gomega.Equal(f.now.UnixNano()))
		gomega.Expect(advanced).To(gomega.BeNumerically(">", high))
		_, err = l.VMResources()
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(task049Marker(l)).To(gomega.Equal(before))
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())

		tables := task049TableDigests(f.db)
		reads := map[string]func() error{
			"jobs.list":        func() error { _, err := l.JobsPage(JobsQuery{Limit: 10}); return err },
			"jobs.list active": func() error { _, err := l.JobsPage(JobsQuery{Limit: 10, Active: true}); return err },
			"jobs.list attr":   func() error { _, err := l.AttributedJobsPage(JobsQuery{Limit: 10}); return err },
			"resources.list":   func() error { _, err := l.ResourcesPage("", 10); return err },
			"resource.inspect": func() error { _, err := l.ResourceStatus("local-a"); return err },
			"lock resource":    func() error { _, err := l.ResourceStatus("review"); return err },
			"inspect":          func() error { _, err := l.Snapshot(job.JobID); return err },
			"queue blocker":    func() error { _, err := l.QueueBlocker(job.JobID); return err },
			"attribution":      func() error { _, _, err := l.JobAttribution(job.JobID); return err },
			"supplementary":    func() error { _, err := l.PublicSupplementaryEvidence(job.JobID); return err },
			"events":           func() error { _, err := l.EventsAfter(job.JobID, 0, 10); return err },
			"locks.list":       func() error { _, err := l.LocksList("review"); return err },
			"locks.list page":  func() error { _, err := l.LocksQueryPage(LocksQuery{LockID: "review", Limit: 10}); return err },
			"locks.list active": func() error {
				_, err := l.LocksQueryPage(LocksQuery{LockID: "review", Limit: 10, Active: true})
				return err
			},
			"locks.list attr":  func() error { _, err := l.AttributedLocksPage(LocksQuery{LockID: "review", Limit: 10}); return err },
			"lock request":     func() error { _, err := l.InspectLockRequest(grant.Current.RequestID); return err },
			"nearest deadline": func() error { _, _, err := l.NearestLockDeadline(); return err },
			"vm resources":     func() error { _, err := l.VMResources(); return err },
			"result (unfinished)": func() error {
				_, err := l.Result(job.JobID)
				gomega.Expect(err).To(gomega.HaveOccurred())
				return nil
			},
			"check grant": func() error {
				_, err := l.CheckLockGrant(LockGrantReference{InstallationID: "installation-lock-test", LockID: "review", GrantID: grant.Current.GrantID, Generation: grant.Current.Generation}, "review")
				return err
			},
		}
		for name, read := range reads {
			gomega.Expect(read()).To(gomega.Succeed(), name)
			gomega.Expect(task049Marker(l)).To(gomega.Equal(before), name)
		}
		gomega.Expect(commits.Load()).To(gomega.BeZero())
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())
		gomega.Expect(task049TableDigests(f.db)).To(gomega.Equal(tables))
	})

	ginkgo.It("lets clock-only progress pass silently and counts only due work and wake discontinuities", func() {
		f := newLockFixture()
		l := f.ledger
		a := f.acquire("a")
		gomega.Expect(a.Current.State).To(gomega.Equal("granted"))
		highwater := func() int64 {
			var high int64
			gomega.Expect(f.db.QueryRow(`SELECT highwater_ns FROM managed_lock_clock`).Scan(&high)).To(gomega.Succeed())
			return high
		}
		sweep := func(advance time.Duration) {
			f.now = f.now.Add(advance)
			gomega.Expect(l.SweepLocks()).To(gomega.Succeed())
		}

		// 1. A granted lock not yet due: five one-second sweeps commit only the clock.
		base, ch := l.ChangeMarker()
		for range 5 {
			sweep(time.Second)
			gomega.Expect(highwater()).To(gomega.Equal(f.now.UnixNano()))
		}
		gomega.Expect(task049Marker(l)).To(gomega.Equal(base))
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())

		// 2. A queued request before its deadline: unchanged.
		seconds := int64(30)
		queued, err := l.AcquireLock(LockAcquireRequest{LockID: "review", RequestKey: "b", Holder: "holder-b", QueueSeconds: &seconds}, "installation-lock-test", nil)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(queued.Current.State).To(gomega.Equal("queued"))
		base = task049Marker(l)
		sweep(10 * time.Second)
		gomega.Expect(task049Marker(l)).To(gomega.Equal(base))

		// 3. The queue deadline is reached: +1.
		f.now = *queued.Current.QueueDeadline
		gomega.Expect(l.SweepLocks()).To(gomega.Succeed())
		gomega.Expect(f.list().Requests[1].State).To(gomega.Equal("queue_expired"))
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(base.Generation + 1))

		// 4. The liveness deadline is reached: +1.
		base = task049Marker(l)
		f.now = *a.Current.LivenessDeadline
		gomega.Expect(l.SweepLocks()).To(gomega.Succeed())
		gomega.Expect(f.list().Requests[0].State).NotTo(gomega.Equal("granted"))
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(base.Generation + 1))

		// 5. A new wake marker with no live lock: +1 (a named spurious advance).
		base = task049Marker(l)
		f.wake = "wake-049-a"
		sweep(time.Second)
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(base.Generation + 1))

		// 6. A new wake marker with a granted lock: +1 and the liveness deadline is extended.
		c := f.acquire("c")
		gomega.Expect(c.Current.State).To(gomega.Equal("granted"))
		base = task049Marker(l)
		f.wake = "wake-049-b"
		sweep(10 * time.Second)
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(base.Generation + 1))
		extended := f.list().Requests[2]
		gomega.Expect(extended.RequestID).To(gomega.Equal(c.Current.RequestID))
		gomega.Expect(extended.LivenessDeadline.After(*c.Current.LivenessDeadline)).To(gomega.BeTrue())

		// 7. The same wake marker again: unchanged.
		base, ch = l.ChangeMarker()
		sweep(time.Second)
		gomega.Expect(task049Marker(l)).To(gomega.Equal(base))
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())
	})
})

var _ = ginkgo.Describe("Task049ChangeMarkerVM", ginkgo.Label("integration"), func() {
	ginkgo.It("counts the first and every changing observation and broadcasts a repeat uncounted (D-CO-12)", func() {
		t := ginkgo.GinkgoT()
		db, l := openLedger(t, filepath.Join(t.TempDir(), "vm.sqlite"), 1)
		defer db.Close()
		vmScheduling(t, l, "vm-other", 2, "stopped", false)
		spec := task049VMSpec("vm-049", 1)
		gomega.Expect(l.RegisterResource(encode(t, spec))).To(gomega.Succeed())
		commits := contextRefsCommits(l)
		revision := int64(1)
		evidence := 0
		observe := func(power string, expected int64) (int64, error) {
			evidence++
			return l.ObserveVM(VMObservation{ResourceID: "vm-049", ConfigRevision: revision, VMUUID: spec.VM.UTMVMUUID, Power: power, ExpectedObservationRevision: expected, EvidenceDigest: fmt.Sprintf("%064x", evidence)})
		}
		// step observes once and checks the marker delta, the broadcast and
		// the exact write set against every table.
		step := func(name, power string, expected int64, counted bool, columns []string) int64 {
			before, ch := l.ChangeMarker()
			commitsBefore := commits.Load()
			tables := task049TableDigests(db)
			var row task049ObservationRow
			first := expected == 0
			if !first {
				row = task049Observation(db, "vm-049")
			}
			others := task049OtherObservations(db, "vm-049")
			next, err := observe(power, expected)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), name)
			gomega.Expect(next).To(gomega.Equal(expected+1), name)
			delta := uint64(0)
			if counted {
				delta = 1
			}
			gomega.Expect(task049Marker(l)).To(gomega.Equal(ChangeMarker{Epoch: before.Epoch, Generation: before.Generation + delta}), name)
			gomega.Expect(task049Closed(ch)).To(gomega.BeTrue(), name+": every observation still broadcasts")
			gomega.Expect(commits.Load()-commitsBefore).To(gomega.Equal(int64(1)), name)
			after := task049TableDigests(db)
			for table, sum := range tables {
				if table != "managed_vm_observations" {
					gomega.Expect(after[table]).To(gomega.Equal(sum), name+": "+table)
				}
			}
			gomega.Expect(after).To(gomega.HaveLen(len(tables)), name)
			gomega.Expect(task049OtherObservations(db, "vm-049")).To(gomega.Equal(others), name)
			if !first {
				gomega.Expect(task049ChangedColumns(row, task049Observation(db, "vm-049"))).To(gomega.Equal(columns), name)
			}
			return next
		}
		repeat := []string{"observation_revision", "evidence_digest"}
		changing := []string{"power", "observation_revision", "evidence_digest"}
		r := step("(a) first observation", "stopped", 0, true, nil)
		r = step("(b) same power", "stopped", r, false, repeat)
		r = step("(b) same power again", "stopped", r, false, repeat)
		r = step("(c) stopped to uncertain", "uncertain", r, true, changing)
		r = step("(d) uncertain to started", "started", r, true, changing)
		r = step("(e) started again", "started", r, false, repeat)

		// (f) A new configuration revision is counted when registered and
		// again on the first observation under it.
		before := task049Marker(l)
		spec.Revision = 2
		gomega.Expect(l.UpdateResource(encode(t, spec), 1, 1)).To(gomega.Succeed())
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(before.Generation + 1))
		revision = 2
		r = step("(f) started under a new configuration revision", "started", r, true, []string{"config_revision", "observation_revision", "evidence_digest"})
		r = step("(f) repeated under the new revision", "started", r, false, repeat)

		// (g) A stale expected revision commits nothing and broadcasts nothing.
		before, ch := l.ChangeMarker()
		commitsBefore := commits.Load()
		_, err := observe("stopped", r-1)
		gomega.Expect(err).To(gomega.MatchError(ErrStale))
		revision = 1
		_, err = observe("stopped", r)
		gomega.Expect(err).To(gomega.MatchError(ErrStale))
		gomega.Expect(task049Marker(l)).To(gomega.Equal(before))
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())
		gomega.Expect(commits.Load()).To(gomega.Equal(commitsBefore))
	})

	ginkgo.It("refuses an observation during a pending transition and counts ConfirmPower (positive control)", func() {
		t := ginkgo.GinkgoT()
		db, l, admitted, intent := hostStopFixture(t)
		defer db.Close()
		commits := contextRefsCommits(l)
		before, ch := l.ChangeMarker()
		_, err := l.ObserveVM(VMObservation{ResourceID: "target", ConfigRevision: 1, VMUUID: fmt.Sprintf("%08d-1111-4111-8111-111111111111", 2), Power: "started", ExpectedObservationRevision: 1, EvidenceDigest: digest})
		gomega.Expect(err).To(gomega.MatchError(ErrBusy))
		gomega.Expect(task049Marker(l)).To(gomega.Equal(before))
		gomega.Expect(task049Closed(ch)).To(gomega.BeFalse())
		gomega.Expect(commits.Load()).To(gomega.BeZero())

		gomega.Expect(l.RecordPowerCommandReturn(intent.Identity, "stop", true, digest)).To(gomega.Succeed())
		returned := powerProgress(db, intent.Identity.OperationGeneration)
		victim := task049Observation(db, "victim")
		events, err := l.EventsAfter(admitted.JobID, 0, 100)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		before = task049Marker(l)
		gomega.Expect(l.ConfirmPower(PowerConfirmation{Identity: intent.Identity, ExpectedStage: returned.Stage, VictimPower: "stopped", TargetPower: "stopped", EvidenceDigest: digest})).To(gomega.Succeed())
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(before.Generation + 1))
		gomega.Expect(task049Observation(db, "victim")).NotTo(gomega.Equal(victim))
		after, err := l.EventsAfter(admitted.JobID, events.CurrentCursor, 100)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		kinds := []string{}
		for _, e := range after.Events {
			kinds = append(kinds, e.Kind)
		}
		gomega.Expect(kinds).To(gomega.ContainElement("power_observed"))
	})

	ginkgo.It("counts ResolvePowerCessation (positive control)", func() {
		t := ginkgo.GinkgoT()
		db, l, admitted, intent := hostStopFixture(t)
		defer db.Close()
		gomega.Expect(l.MarkInterrupted()).To(gomega.Succeed())
		s, err := l.PowerRecoverySnapshot("target")
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		q := PowerCessation{Schema: "haepari.power-cessation/v2", Identity: intent.Identity, ExpectedStage: s.Intent.Stage, SnapshotDigest: RecoveryDigest(s), ClientDigest: RecoveryDigest("public-request"), MutationKey: "power-cessation-049", TargetPower: "stopped", VictimPower: "stopped", Evidence: RecoveryEvidence{Source: "operator-attested", Observer: "fixture", ObservedAt: time.Now().UTC(), Mechanism: "power-command-and-effects-ceased/v1", Digest: RecoveryDigest("external-proof"), Reference: "power:1"}}
		events, err := l.EventsAfter(admitted.JobID, 0, 100)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		before := task049Marker(l)
		_, err = l.ResolvePowerCessation(q)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(task049Marker(l).Generation).To(gomega.Equal(before.Generation + 1))
		after, err := l.EventsAfter(admitted.JobID, events.CurrentCursor, 100)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		kinds := []string{}
		for _, e := range after.Events {
			kinds = append(kinds, e.Kind)
		}
		gomega.Expect(kinds).To(gomega.ContainElement("power_cessation"))
	})
})

var _ = ginkgo.Describe("Task049ChangeMarkerRace", ginkgo.Label("integration"), func() {
	ginkgo.It("never loses or reorders a counted commit between a read and a wait", func() {
		t := ginkgo.GinkgoT()
		path := filepath.Join(t.TempDir(), "race.sqlite")
		db, err := sqlite.Open(path)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		defer db.Close()
		l, err := NewLedger(db, 1)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		start := task049Marker(l)
		target := start.Generation + 400
		var failures atomic.Int64
		var problems sync.Map
		fail := func(format string, args ...any) {
			failures.Add(1)
			problems.Store(fmt.Sprintf(format, args...), true)
		}
		var readers, writers sync.WaitGroup
		for reader := range 8 {
			readers.Add(1)
			go func() {
				defer readers.Done()
				last := start.Generation
				for last < target {
					m, ch := l.ChangeMarker()
					if m.Epoch != start.Epoch || m.Generation < last {
						fail("reader %d regressed: %v after %d", reader, m, last)
						return
					}
					last = m.Generation
					if last >= target {
						return
					}
					select {
					case <-ch:
					case <-time.After(10 * time.Second):
						fail("reader %d missed a wake at %d", reader, last)
						return
					}
					woken := task049Marker(l)
					if woken.Generation <= m.Generation {
						fail("reader %d woke without an advance: %d <= %d", reader, woken.Generation, m.Generation)
						return
					}
					last = woken.Generation
				}
			}()
		}
		for range 8 {
			writers.Add(1)
			go func() {
				defer writers.Done()
				for range 50 {
					if _, err := l.BindInstallation("installation-race"); err != nil {
						fail("bind: %v", err)
						return
					}
				}
			}()
		}
		writers.Wait()
		readers.Wait()
		problems.Range(func(key, _ any) bool {
			ginkgo.GinkgoWriter.Println(key)
			return true
		})
		gomega.Expect(failures.Load()).To(gomega.BeZero())
		gomega.Expect(task049Marker(l)).To(gomega.Equal(ChangeMarker{Epoch: start.Epoch, Generation: target}))
	})
})
