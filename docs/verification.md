# Verification and release acceptance

No case in this document is marked executed. The TASK-034 host probe ([record](records/TASK-034-utm-probe.md)) observed some of the behavior behind V47 and V58, but it is not a case execution. Each implementation task supplies focused evidence; the final release combines the exact artifact identities and results. Passing unit tests does not prove the required real-VM loop or human observations. Consumer-specific installed-skill and migration cases are optional.

The accepted [TASK-027 release record](records/TASK-027-release-acceptance.md) holds the exact-candidate local, package, running-VM, and human observations, with an assertion mapping for each mandatory invariant. It does not change the case definitions in this document. No case below is marked executed by that acceptance.

## Operational readiness before consumer integration

EPIC-009 is `Completed`. Its TASK-016/TASK-038 real-VM and TASK-039 native local caller records retain their exact candidates and limits. The historical TASK-038 campaign included 50 MiB logs, thirty Jobs, SSH interruption and installed controller restart; those observations are not recurring development or release obligations. The full campaign remains an explicit optional tool.

Design Revision 3.5 uses the scope and approval rules in [ADR-0020](architecture-decision-records/0020-local-development-scope.md). Reuse one already-running registered VM. Real VM power/reboot, host logout, actual DHCP expiry, multi-day operation, identity-refusal experiments and two-VM campaigns are optional hardening; DF-001–004 do not block TASK-027. Existing runtime guards and local regression fixtures remain mandatory. Removed scenarios are unobserved limits, not passes.

## Layers

| Layer | Scope | Environment |
| --- | --- | --- |
| Unit/integration | Contracts, SQLite, queues, race/crash injection, identity refusal, process supervision and fake/native guest execution | Private local state and test-owned subprocesses; no managed VM or installed-service replacement |
| Local E2E | Built public CLI, foreground controller, sealed input, failure, result, replay and controller restart | Isolated state/root/socket and test-owned processes |
| Running-VM core E2E | Success, meaningful failure, cancel, timeout, logs/outputs, SSH observation reconnection, verified cleanup and successor reuse | One already-running registered VM; exact tested candidate |
| General manual | Ready is not PASS; explicit observer/scenario result, collection and cleanup | One small offline guest scenario at release; local/fake coverage during development |
| Packaged service/skill | Exact package files, documented CLI flow and isolated service lifecycle | TASK-025/027 installation scope; no default model/provider evaluation |
| Consumer-owned optional | Product skill discovery/behavior and old-state migration | Consumer-selected recipe/environment; no Haepari release obligation |
| Deferred external | External-client proposal, subject to B1/B2 redesign | Not a v0.1.0 gate |

The mandatory V-cases below specify invariants, not a demand to reproduce each fault on a live VM. Use bounded local/fake-native fixtures for wrong identity, boot/PID reuse, power races, storage and concurrency faults. Confirm the supported VM execution/SSH/collection boundary with the small running-VM core loop. Requalify installed-service interruption when service supervision or packaging changes, not for every task. Missing selected live prerequisites fail that live gate without blocking independent local development.

## Mandatory failure matrix

| Case | Scenario | Required invariant |
| --- | --- | --- |
| V01 | Two daemons start concurrently | One controller owns the state; the other cannot dispatch. |
| V02 | Two callers submit the same key concurrently | One admission and one workload; both callers see its ID. |
| V03 | Reply lost after durable admission | Same-key recovery returns the original job. |
| V04 | Same key with changed payload | Conflict before execution. |
| V05 | Purge an old finished job, then retry its key | Tombstone prevents a new workload. |
| V06 | Change/delete source bytes while queued | Sealed inputs are used; changed source is not reopened. |
| V07 | Traverse paths, inject links, duplicate case-folded paths | Rejection without writing outside owned roots. |
| V08 | Multiple jobs target one VM | At most one lease from prepare through cleanup. |
| V09 | Another independent resource has work (`global_limit` of at least 2) | It can progress while the VM is occupied or quarantined. |
| V10 | Daemon crashes after lease commit, before spawn | Reconcile; no blind redispatch. |
| V11 | Runner crashes during spawn acknowledgement | Inconclusive until actual state is established; no automatic repeat. |
| V12 | CLI wait ends or its connection closes | Job persists and can be reattached. |
| V13 | Workload forks a child or leaves stdout open | Bounded group/pipe handling; uncertainty is explicit. |
| V14 | Cancel races with workload exit or arrives after completion | One immutable result; known workload failure remains recorded, terminal verdict and capacity cannot be rewritten by a late cancel. |
| V15 | SSH disconnects while guest work runs | Same run is reattached; no duplicate install/test. |
| V16 | Injected guest boot change and reused PID | Boot identity blocks incorrect process attachment. |
| V17 | Wrong SSH key, VM UUID, MAC-to-address lease or guest boot/run identity | No candidate installation or cleanup of foreign state; an unexpired pre-start lease is accepted only after all current identity checks. |
| V18 | A second job runs on the persistent VM after a passed, failed or cancelled job with verified cleanup | None of the earlier jobs' Haepari files or runners remain; no clone, delete or reset call is made; files outside the job root are untouched. A resource retaining required evidence cannot run that successor. |
| V19 | Preparation fails after partially changing guest | Cleanup still executes under the lease. |
| V20 | Required logs are missing, host disk fills or collection fails after workload termination | No PASS. Preserve known workload outcome, protected guest evidence paths, collection gap and retention reason; proven termination may settle INCOMPLETE while the VM remains quarantined. |
| V21 | VM Job cleanup/health check fails or required evidence is retained | Resource is quarantined and next VM Job cannot start; cleanup_outcome=failed while required owned files remain. |
| V22 | Stale recovery token arrives after a new lease | Reject without touching the later job. |
| V23 | Manual environment is ready but no result exists | It remains awaiting_manual or finishes INCOMPLETE after recovery. |
| V24 | Two conflicting manual completions | Revision/conflict checks prevent overwritten outcomes. |
| V32 | Candidate Haepari is tested | Stable controller and its real state/socket remain unchanged. |
| V33 | Haepari store is too new or migration fails | Refuse unsafe startup; retain recoverable state. |
| V34 | Live endpoint/credential prerequisites missing | INCOMPLETE, with no silent skip, authentication, or production fallback. |
| V35 | A resource's VM identity changes after request admission | The job keeps its resolved revision or blocks explicitly. |
| V36 | Ordinary tests run without VM | Standard local gate works; explicit VM gate fails with a prerequisite gap. |

V25–V31 are consumer-owned optional cases, outside Haepari release acceptance. A test may cover several cases, but each case must map to an actual assertion. Fault injection stays bounded and private to tests. Production code cannot enable arbitrary failure injection by an untrusted job.

## Resource and performance checks

Verify configured request/log/artifact/event bounds, streaming and visible truncation/gaps with bounded local fixtures. A running-VM smoke collects small declared logs and output digests and retains existing result timings without a separate throughput benchmark.

The historical design targets (1,000 queued Jobs/four active local Jobs below 256 MiB controller memory; 1 GiB log with less than 32 MiB growth after warm-up), percentile measurements and thirty-Job soak are optional measurements unless their performance is explicitly advertised. An unmeasured target is neither a release blocker nor a supported performance claim. Protected evidence must not be silently discarded to satisfy a limit.

## Consumer-owned optional cases

These stable IDs describe optional consumer recipe assertions and contribute zero to the mandatory matrix. They are not owned by active Haepari tasks.

| Case | Scenario | Consumer assertion |
| --- | --- | --- |
| V25 | Candidate skill has missing/extra/stale files | Installation verification fails and the result records the difference; Haepari leaves the files in place. |
| V26 | Shared/home/project duplicate skill exists | The consumer identifies the effective discovery conflict. |
| V27 | Skill bytes match but the native session cannot discover it | Discovery remains failed/unverified; file checks do not mask it. |
| V28 | Binary version unchanged, skill-only candidate | Correct candidate identity and behavior and cleanup evidence are recorded. |
| V29 | Old version creates state; candidate upgrades | Data/configuration/identity invariants and post-upgrade writes hold. |
| V30 | Migration is interrupted or retried | Native recovery is safe; no duplicate logical work. |
| V31 | Busy work exists during update | The declared resume or refuse/drain policy is observed. |

## Migration evidence

This section is optional consumer recipe guidance, not a Haepari v0.1.0 gate. Haepari’s own storage compatibility remains mandatory under V33.

Retain source/target profile and artifact digests, exact old-state creation commands, pre-upgrade assertions, expected invariants, actual installation/migration commands, post-upgrade checks, restart checks, and interruption recovery. All state is synthetic or explicitly approved test data. Do not copy production databases or account stores into the VM.

Where prior fixtures are generated by an old binary, that artifact must be verified. Handwritten old schemas alone are supplementary fixtures, not the sole real migration evidence. Downgrade testing is separate and only required when supported. An unsupported migration must leave the prior state intact enough for its documented recovery.

## Manual and live evidence

Record observer, exact job/profile/candidate/test identity, scenario, observed action/result, and any missing checks. A default suite never starts a paid provider. Explicit live tests declare endpoints and spending/time boundaries. The queue reports their completion state without pretending to verify a model's internal decisions.

The native `use-haepari` skill is verified for managed submit-once, wait, same-ID observation, cancellation and recovery. Verify no nested capacity acquisition, no nested blocking wait and no automatic rerun of uncertain work. Explicit cancel and honest cleanup/manual/native-outcome reporting remain required. Verify the packaged skill files, examples and documented flow against the installed CLI. A fresh model/provider session and probabilistic behavior grading are optional consumer checks, not a release prerequisite. The test controller remains independent of the candidate skill and binary under evaluation.

TASK-014 may record an early real-guest SSH detach/reconnect/receipt/cancel smoke observation when an authorized guest is available. It is exploratory, optional for local and fake-backend work, and cannot complete TASK-016 or F2. TASK-016 still supplies mandatory real-backend qualification; the accepted TASK-034 host probe remains unchanged.

## v0.1.0 release checklist

- [ ] Every mandatory requirement has reviewed evidence and no unsupported PASS claim; optional consumer/hardening cases are excluded explicitly.
- [ ] Unit/integration tests and all 58 mandatory invariants are covered in their declared layers; the seven consumer cases are optional.
- [ ] Actual execution is recorded for each advertised platform/backend.
- [ ] The exact packaged candidate passes local and already-running single-VM core auto/manual flows; no full historical campaign rerun is required. E01 through E20 remain deferred.
- [ ] Advisory lock cases V59–V64 pass, and `advisory-lock/v1` appears in the capability output.
- [ ] Contracts are frozen at gates F1 (TASK-012), F2 (TASK-016) and F3 (TASK-020), and the TASK-004 and TASK-034 decision records are reviewed.
- [ ] Installed CLI, daemon service and full same-release skill are verified.
- [ ] A second job on the persistent VM finds none of the first job's Haepari files, and nothing outside the job directory is reset.
- [ ] Initial Haepari schema creation, too-new rejection, synthetic migration-framework fixtures and supported recovery are verified. Consumers select product old-state migration when their own release policy requires it. Actual Haepari prior-public-release migration is N/A until a predecessor exists.
- [ ] One ordinary offline manual scenario has explicit observations and safe cleanup; no product-specific skill/migration or paid-provider evaluation is required.
- [ ] Exact archive/executable/skill identities and capabilities are frozen in the producer handoff.
- [ ] Publication, installation on the real host, and Aquarium adoption remain separate actions.

## Additional active managed cases

| Case | Scenario | Required invariant and evidence class |
| --- | --- | --- |
| V37 | EPIC-001 local walking skeleton | Isolated controller, harmless command, committed ID, blocking wait, truthful result and same-key reconnect with one execution; local integration. |
| V38 | Parent holds global limit one and requests another resource | Reject nested acquisition before admission; non-blocking reads and observation of terminal Jobs remain allowed, but blocking wait on a non-terminal Job is rejected; local concurrency. |
| V39 | Several occupied slots and a parent requests another resource | Reject nested acquisition independently of spare resource capacity; local concurrency. |
| V40 | Sleep/wake/restart crosses queue, execution and manual deadlines | Queue expiry without lease; execution/manual cancellation with proof; no monotonic serialization or wait-cancel confusion; local integration. |
| V41 | Resource/global limit updates, VM identity change and removal | Existing reservations survive; queued revision binding, drain/cancel receipts and stale mutation fences hold; local integration plus fake UTM. |
| V42 | Machine-observed versus operator-attested recovery | Exact plan/receipt identity, provenance and stale-token rejection; unknown execution stays occupied; local integration plus UTM recovery. |
| V43 | A request or resource definition uses external execution mode | Rejected as `UNSUPPORTED` without admission; no lease command or external capability is exposed; local integration. |
| V44 | argv values contain spaces, quotes and shell metacharacters | Each value stays one argument; shell execution happens only through an explicit shell executable and arguments; fixture/unit. |
| V45 | A caller with an occupying parent context blocks on a queued job through `wait`, `run`, `events --follow` or `logs --follow` | `run` rejects admission with `NESTED_ACQUISITION_REJECTED`; the three direct observers return `NESTED_WAIT_REJECTED`. Non-blocking reads and observation of terminal jobs still work; a context chain crossing two installations is checked per installation; local concurrency. |
| V46 | The controller exits or restarts under the development LaunchAgent while a local runner works | The runner survives in its own session and process group; the controller reattaches it or records an interrupted execution with retained occupancy; no rerun; macOS supervision. |
| V47 | UTM is controlled from the service context | `utmctl` operations work from the LaunchAgent in the Aqua session without a signing identity, as TASK-034 observed; a missing session or a refused `utmctl` call is a prerequisite gap, never a host fallback; real UTM (TASK-034, TASK-016). |
| V48 | `HAEPARI_HOME` yields a socket path over the platform limit | Rejected before bind or any mutation; tests use short socket roots; local integration. |
| V49 | Operator-owned VM power and historical power-transition protection | New reservations issue no power command and create no power intent. The selected VM must be observed started; otherwise the Job retains its original queue deadline with `vm_not_started`, no lease and no effect. Unrelated running VMs do not block a selected ready VM. Exact unissued legacy claims drain safely; returned-stop proof can produce `stop_retained`; issued/uncertain/malformed claims stay protected without reissue. Durable original-generation no-guest proof applies before SSH and after startup drain, with one no-effect settlement and capacity return. Local/fake fixtures verify these paths; no live power experiment is required. |
| V50 | A second resource names an already registered VM UUID or MAC address, or an unknown UUID | Registration fails without VM control; fixture/unit. |
| V51 | Reserved cancel or proven no-effect preparation failure; queued cancel; replay/restart around settlement; interruption during cleaning/settling; recovery while occupied; evidence retention and multi-slot quarantine | Reserved no-effect cancel finishes CANCELLED and preparation failure INCOMPLETE, both with `cleanup_outcome=not_needed` and exactly one `(-1,-1)` return; queued cancel remains `(0,0)`. Immutable result, lease return and terminal event commit atomically, so replay/restart cannot duplicate them. Existing pause/quarantine survives settlement; uncertain workload, collector or VM power effects cannot use this path. Cleanup/settlement resumes from durable intent; unproven termination retains occupancy; resource recover is blocked while occupied; local integration plus fake UTM. |
| V52 | Sealed input is corrupted, or a pinned prerequisite disappears, while a job is queued | The job finishes INCOMPLETE without a lease; a prerequisite unavailable at admission is rejected without consuming the key; local integration. |
| V53 | Collection deadline, unstopppable collector, or protected guest evidence across restart | Partial evidence is recorded; stopped processes permit INCOMPLETE settlement without deleting protected files, while unproven termination stays reconciling with occupancy. Bounded re-collection and authorized disposal precede cleanup/health verification; original terminal verdict stays immutable; local integration plus fake UTM. |
| V54 | The same request key and payload are resent after a resource update | The original admission is returned with the identities resolved at admission; local integration. |
| V55 | CLI and controller share no protocol version | `PROTOCOL_UNSUPPORTED` before any mutation; local integration. |
| V56 | The store is opened on darwin | `fullfsync` and `checkpoint_fullfsync` are on; if the driver ignores them, the power-loss durability claim is recorded as blocked; macOS supervision (TASK-004). |
| V57 | Haepari installation, service lifecycle and default jobs run on a host that has legacy development state | No deletion of `~/.aquarium-dev`, foreign Git hooks, Sorage data or host skills; a before/after file-system audit shows only Haepari-owned paths changed; installed release observation. |
| V58 | VM A has a proven no-effect prerequisite failure: unknown registered UUID, unexpected utmctl status, expired post-start lease, ambiguous/missing lease, stale lease after restart, Error from event with exit 0, or wrong SSH host key; also test unexpired pre-start lease and renewal on a continuously running VM | Reject expired entries regardless of creation time; a pre-start unexpired entry needs current pinned key and guest MAC/boot/run identity. Missing expiry or identity fails without alternate discovery or installation. A alone pauses `vm_unavailable` before its reserved Job finishes INCOMPLETE with legitimate `not_needed` cleanup and one capacity return; later A Jobs stay queued while VM B and independent local resources remain eligible. A stale failure cannot pause a newer registration; existing quarantine remains, uncertain power effects stay protected, and only explicit readiness-verified resume restores A dispatch; bounded local/fake-native fixtures exercise these fault invariants, including logical VM B isolation. TASK-016 retains historical real-UTM boundary evidence; actual DHCP expiry and a second live VM are optional DF-001/DF-004 experiments, not new V58 acceptance prerequisites. |
| V59 | Two cooperating callers acquire capacity-one mulgae-review; parent acquires and child borrows | FIFO grants never have two holders. Borrower validates installation, lock, grant ID/generation and live state; child success, failure or cancellation does not renew or end the parent grant. Owner later releases; local integration. |
| V60 | Lost/replayed acquire, changed key payload, ended request replay, or inherited grant for wrong installation/lock | Original request is recovered without a second queue entry; changed payload or wrong installation/lock is CONFLICT. An ended request replay exits 4; invalid borrowed grant is never reacquired under a new key; local integration. |
| V61 | A holder stops renewing; a waiter leaves before its grant; a holder runs `keepalive` until the maximum hold; an operator forces a release or cancellation | The stopped holder's grant and the unclaimed grant each end as `hold_expired` after one liveness window. `keepalive` renews until the maximum hold ends the grant. Forced actions are recorded with their reasons. Local integration. |
| V62 | Locks are held while managed local and VM jobs run; a managed job's workload acquires a lock; the lock resource is paused, recovered or removed | Locks consume no managed or global capacity. The nested acquisition is rejected with `NESTED_ACQUISITION_REJECTED`. Pausing stops new grants only, recovery returns `UNSUPPORTED`, and removal is refused while requests exist. Local integration. |
| V63 | The controller restarts, or the host sleeps, while a grant is held and callers wait | Grants, FIFO order and deadlines survive. On startup and wake, each live grant first gets a fresh liveness window (never past its maximum hold), and then deadlines are applied before any new grant. A holder that keeps renewing never loses its grant because of the stop or sleep. A holder that died ends one window later. Nothing is extended past its maximum hold by a clock jump. Local integration. |
| V64 | Stale release/renew after a successor grant, stale inherited grant, wait timeout or queue expiry | Old release returns its terminal receipt without touching the successor. Stale inherited grant and renew report LOCK_EXPIRED; the borrower does not acquire again. Wait timeout exits 5 with request queued; queue expiry exits 4; fixture/unit. |
| V65 | Finished local and VM jobs report `timings` | Admission, reservation and phase timestamps are present, and UTM VM start (when needed), SSH ready, transfer, collection and cleanup step durations are present, so queue wait and VM cycle phases can be derived. Fixture plus real UTM (TASK-016). |

V53's end-to-end fixture starts with a terminated workload and a host collection failure (for example, full disk), preserves required guest evidence, restarts the controller, proves the resource refuses a successor Job, re-collects through resource recovery, completes file cleanup and health verification, and confirms that the original INCOMPLETE verdict is unchanged. A second branch names evidence loss in an authorized disposal plan and records its outcome; an unproven workload or collector termination retains managed occupancy instead of settling. V14/V20/V23/V40/V51–V53 provide table-driven final-verdict combinations, including known failure with incomplete evidence/cleanup, explicit/queued/late cancellation, deadlines, preparation failure and valid `not_needed` paths.

## Additional active managed cases

These v0.1.1 cases are selected contracts, not executions. TASK-040 owns their definition and mapping. Their delivery observations belong to TASK-041 through TASK-045 and do not qualify a future official artifact. V01–V65 and their accepted historical evidence are unchanged.

| Case | Scenario | Required invariant |
| --- | --- | --- |
| V66 | Isolated development setup, harmless local Job, exact drained candidate replacement and authorized single-VM handover | Separate installation/root/socket and immutable candidate selection; shared-state sentinels unchanged; shared VM drained and paused before development use, development cleanup/pause verified before handback. TASK-041 actual scoped service/local observation. |
| V67 | Release v2 default/non-default services and legacy service-plan refusals | Default release lifecycle preserves state; legacy non-default release v1 and development v1/v2 retain bytes/guards; default development/legacy release-v1, foreign owners, modified binaries and mismatched plan/plist refuse. TASK-042 disposable HOME/unit and scoped service observation. |
| V68 | Move and reverse move of retained local/fake-VM history, including manual records and negative or missing evidence | Same installation, keys, resource revisions, immutable results/receipts/digests and original file identities; valid query/log/export/replay works without another workload. Current unresolved holds block relocation; historical FAIL/INCOMPLETE/gaps are not repaired or rejected merely for their verdict. TASK-043 integration/E2E; TASK-044 package coverage. |
| V69 | Process interruption during partial journal/snapshot/owner publication staging and before/after prepared journal, backup mkdir/identity binding/manifest, terminal snapshot/successor publication, no-replace rename, owner update and reverse move, plus same-plan/conflicting retries | Durable original-plan journal reconciles exactly one original root; no duplicate move, renewed Job authority or false completion; partial daemon startup refuses. Interrupted unpublished staging remains outside the installation inventory and untouched; same-plan recovery uses fresh descriptor-owned staging, with unchanged root/ledger/history guards and no recursive ownership journal. An unbound partial backup stays unproven and permits only verified pre-move rollback, while durably bound backups continue under their original identity. Terminal history is preserved before exact-predecessor succession; old mutations are fenced and stored status receipts remain readable where locatable. Backup verification includes WAL and all retained payloads. Rollback refuses new work and never downgrades a schema. TASK-043 deterministic subprocess/fault fixtures. |
| V70 | Busy/queued/unknown state, unresolved effects or cleanup, foreign or changed input, replaced root/file/parent/backup/history/staging, unbound partial backup, conflicting predecessor, unexpected root-local temporary file, existing target, symlink or other filesystem | Refusal before unsafe effect; retain source, current evidence and exact recoverable backup/journal; never adopt an unproven directory or lost-creator staging, merge, copy-fallback, force release or signal foreign state. Full-inventory revalidation permits only exact published operation-bound metadata/history deltas, with no prefix-based temporary-file exclusion. TASK-043 local/fake-native fixtures. |
| V71 | Exact extracted v0.1.1 package, preservation/recovery fixture matrix and small already-running single-VM loop | Current focused/common/package evidence and bounded success/failure/cancel/timeout/log-output/original-run reconnect/cleanup/successor plus ordinary actual manual observation; preserve distinct workload/evidence/native/consumer cleanup outcomes. No historical full campaign or power experiment. TASK-044 exact-candidate qualification. |
| V72 | Current Aquarium consumer-contract comparison and disposable upgrade/relocation rehearsal | Packet binds candidate identities, compatibility, external-reference inventory, official-combination checks still due and a later operational owner; no shared host migration, message, consumer acceptance or release is inferred. TASK-045 rehearsal and source-backed handoff review. |

### v0.1.2 observer cases

TASK-046 selected these v0.1.2 cases and owns their definition and mapping, and the [observer contract](contracts/observer.md) holds the detailed assertions. TASK-047 through TASK-051 supplied their executions, recorded in [TESTING](../TESTING.md), and V80 is the source-backed review of the [observer consumer handoff](handoffs/v0.1.2-observer-consumers.md) that TASK-052 prepared. These observations qualify the v0.1.2 candidate only, not a future official artifact. V01–V72 and their accepted historical evidence are unchanged.

| Case | Scenario | Required invariant |
| --- | --- | --- |
| V73 | Attribution replay, digest, merge and bound vectors | Different, missing and reordered refs on replay and saved-key recovery return the original receipt; golden digests are identical with and without refs; explicit-before-ambient merge, CLI de-duplication, ambient values of 4,095, 4,096 and 4,097 bytes, and more than 16 explicit refs refused before connecting. TASK-047 fixture/unit and local integration. |
| V74 | Version directions and storage compatibility | An older CLI against the new controller, a new CLI against an older controller, and closed v0.1.1 decoders against new and mixed pages keep working without refs; Gul's readers handle both controllers; migration from schema 13 to 14 and relocation preserve history and invent no refs. TASK-047, TASK-048 and TASK-051 local integration and exact package. |
| V75 | Opt-in projection and active filters | Unopted responses are byte-identical; opted-in `suite` and refs appear only where selected; active pages over a long ended history; filter-bound cursors; an older closed-decoder borrower against a mixed page; `suite` and refs survive purge. TASK-048 fixture/unit and local integration. |
| V76 | Change marker semantics | No lost change between read and wait, a restart seen as a new epoch, the write-path audit, permitted spurious advances, no advance from clock-only progress or the idle control, a bounded timeout returning the unchanged pair, nested-caller rules, and `-race`. TASK-049 fixture/unit and local integration. |
| V77 | Observer profile documents and fault mode | Manifest parity with the served routes; contract and manifest digests equal served, embedded and archived bytes; the Gul reader check on the candidate bytes; error table equal to the implemented mapping; allowlist kind and field-path coverage; the pinned fault mode; a 103-byte socket path. TASK-050 fixture/unit and local integration; TASK-051 repeats the reader check on the package. |
| V78 | Peer refusal and client-header audit | Same-UID credential on a real Darwin socket; foreign-UID and unreadable-credential refusal followed by a successful same-UID hello on the same server; clean close; audit vectors for maximum, duplicated and invalid headers; audited reads never advance the marker; the audit files survive relocation byte-identically and stay appendable (relocation fixture). TASK-050 fixture/unit and local integration. |
| V79 | Exact v0.1.2 package, reference caller and small running-VM loop | Exact package with its commit, binary and build-environment identity; the small already-running single-VM loop under its own execution envelope; the reference caller's project ref on a case-insensitive volume and through a symlinked parent; the wrapper's `AQUARIUM_CONTEXT` carrier with a v0.1.1 CLI and controller (submits; nothing recorded), a new CLI and v0.1.1 controller (submits; one stderr line; nothing recorded) and a new CLI and controller (recorded); and `git` absent from `PATH` (submits unchanged, no ref, inherited value untouched). TASK-051 exact package and real VM. |
| V80 | Consumer handoff review | The packet binds identities, capabilities, profile documents and digests, examples, limits, the installation-binding rule and the E27-T1 differences; requests name consumer-owned changes; candidate evidence is separate from later official checks; nothing is sent. TASK-052 source-backed packet review. |

## External execution and continuation matrix

These cases preserve design-revision-2 proposals and are **deferred**; B1/B2 are unresolved. They are not v0.1.0 acceptance. The independent fixture client in TASK-032 models native mutation uncertainty and six-role recovery without requiring Mulgae. TASK-027 does not require them. Actual Mulgae/use-mulgae checks remain downstream and cannot be claimed from these fixtures.

| Case | Scenario | Required invariant |
| --- | --- | --- |
| E01 | Managed and external resources compete for global capacity | Reserved grants and uncertain active leases count; neither mode exceeds the shared limit. |
| E02 | An external caller requests with free capacity or while queued | One atomic operation grants or queues; no separate failed try-lock admission race. |
| E03 | Admission/grant reply is lost, then the same key is resent | One request and reserved slot; changed content/owner conflicts and old terminal keys stay terminal. |
| E04 | Two executors activate or begin the same execution intent | Only one binding and first-claim dispatch; all begin replays are reconcile_only. |
| E05 | Client crashes after begin commit before native-start acknowledgement | No automatic native restart or slot release; resolve no-start through checkpoint evidence or retain uncertainty. |
| E06 | Five of six roles succeed and one recoverable role fails | Preserve five native results; authorized exact recovery uses the same lease and no recursive acquisition. |
| E07 | Immediate rerun fails terminally and requires user input | Settle native work, release awaiting_user/incomplete and allow an unrelated queued review to run. |
| E08 | User later authorizes the failed role only | New request key/lease with same operation and exact released parent enters FIFO; no restored priority. |
| E09 | Two callers resume the same logical recovery | Same-key replay or single-successor/live-operation conflict prevents duplicate admission; dispatch remains single-owner. |
| E10 | A stale L1 release arrives while L2 is active | Original receipt or stale rejection; L2 occupancy and owner are unchanged. |
| E11 | Await times out, caller disconnects or native cancel is merely acknowledged | Native work remains occupied until true terminal/no-start evidence; observer state is not execution state. |
| E12 | Daemon restarts or owner liveness is lost | Unproven external work becomes reconciling and retains both slots; owner recovery cannot repeat native start. |
| E13 | Release races a new execution begin | One transaction wins; released requests cannot acquire new begin permits and unresolved intents block release. |
| E14 | Current source or native lineage differs from the root target | Consumer fixture rejects mixed-target composition; Haepari does not merge or reinterpret role results. |
| E15 | Recovered role succeeds but compose is absent or CI fails | Return success remains separate from native publication, coverage and CI. |
| E16 | An optional selected role is missing, or native sources are purged/corrupt | Native-like consumer rejects incomplete recovery; no reconstructed reports, fake role success or silent omission. |
| E17 | External resource permits two segments or its caller bypasses the queue | Capacity is segments, not provider invocations; direct bypass is explicitly outside advisory accounting. |
| E18 | Owner secret, run refs, tombstones or continuation metadata are exported/purged | Secret never leaves private owner state; active/unresolved/tombstone retention prevents unsafe reuse and no native files are deleted. |
| E19 | Queue-backed native capability is missing or a VM test would request its parent slot | Fail the selected path; use isolated fixture controller/resources, no silent direct path or self-deadlock. |
| E20 | Queued/unactivated work is cancelled while activation/begin races | Free capacity only after atomic no-intent proof and authority invalidation; live/uncertain effects stay occupied. |

External owner attestations are evidence about resource return, not independent proof of native product outcomes. Preserve native references and the exact fixture assertion for each row. Mandatory managed cases: 73 (the historical v0.1.0 set V01–V24 and V32–V65, the v0.1.1 set V66–V72, plus the selected v0.1.2 set V73–V80). Consumer-owned optional cases: 7 (V25–V31). V59–V64 cover advisory locks and V65 covers result timings. E01 through E20 remain deferred and need revision for B1/B2 before re-entry.

## Storage verification classes

Initial schema creation, unsupported newer schema rejection and synthetic migration-framework fault tests are active Haepari tests. Actual migration from a prior public Haepari release is not applicable until one exists. Consumers choose any old-version-state and migration obligations under their own recipe/release policy.

TASK-024 M1 observed those synthetic fixtures, including initial schema 12 creation, refusal of a store newer than schema 12, a failed migration boundary with restore, and one isolated canary that kept its own running lease while a second controller used another state root and socket. The release checklist item for this storage class stays open. No case in this document is marked executed. A static review found the nine retained event kinds still present at the three existing allowlist sites: `recovery_intent`, `phase_reconciled`, `vm_prepared`, `vm_retained`, `vm_transport_binding`, `vm_transport_admission`, `vm_retire_intent`, `power_cessation`, and `local_workspace`. History stays retained. The review found no invariant gap that required consolidating or deleting migration history.

TASK-027 adds private layout 13, `evidence-recovery-budget-v13`, and new resource-v2 supplementary recovery plan/private v3 records. Verification covers byte-preserved legacy v1/v2 intents, receipts and deadlines across migration, refused missing/wrong/newer schema identities, signed budget/config fences, saved deadline replay and resource-v1 compatibility. These new checks supplement the historical TASK-024 schema-12 observations; they do not rewrite that evidence.
