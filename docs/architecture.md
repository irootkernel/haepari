# Haepari architecture

Target: v0.1.0. This document specifies the intended system. TASK-001 provides identity reporting and the private foreground controller bootstrap. TASK-033 implements the first local auto-Job path: sealed admission, capacity-one scheduling, execution, collection, settlement and blocking wait. TASK-008 connects durable cancellation admission, bounded local termination, protocol negotiation and reconnectable observers. TASK-009 adds the independent local per-run supervisor and schema 8 receipt import. TASK-010 adds durable common phase settlement, path-sensitive evidence and result timings. TASK-011 implements local restart recovery and isolated installed development-service supervision. TASK-012 adds bounded evidence delivery and schema 9 retention. TASK-015 integrates automatic development VM execution and recovery. The TASK-019 slice adds private schema 10 durable manual sessions, with preparation receipts separated from human completion and an original persisted manual deadline. TASK-023 M1 adds private schema 11 for the accepted effective configuration, its canonical digest, and its audit, without a public wire change. TASK-023 M2a adds private schema 12, identity `job-bounds-v12`, for immutable per-job bounds. TASK-027 adds private schema 13, identity `evidence-recovery-budget-v13`, for resource-bound supplementary recovery budgets without rewriting old intent/receipt bytes or deadlines. TASK-047 adds private schema 14, identity `context-refs-v14`, which stores optional context references for Job admissions and lock requests in a separate table and adds two partial indexes, preserving every schema-13 row and digest. SQLite versions are not public wire versions. The M2a public schemas are closed `haepari.resource/v2` and the `haepari.operator-projection/v1` config view. Exact completion replay survives collection, settlement and restart; unresolved ownership retains capacity. Real release manual observation remains TASK-027.

## Local development profile

Design Revision 3.5 supports one local macOS arm64 machine, one user and one already-running registered persistent VM. General automatic/manual execution is the product; installed-skill and migration assertions are optional consumer recipes. [ADR-0020](architecture-decision-records/0020-local-development-scope.md) narrows release evidence and F3 while preserving frozen workload, ownership and result contracts. The recommended mixed local/VM profile is global limit two and host guest limit one; defaults remain one. Ordinary authorized development scope is reused across Jobs while exact candidate/result identities are recorded automatically.

## System boundary

```text
project Makefile -> Haepari CLI -> private Unix socket -> controller
                                               | SQLite + sealed objects
                                               | managed resource scheduler
                                               +-> local runner
                                               +-> UTM host adapter -> SSH -> guest runner -> project recipe
```

The controller owns input validation and sealing, admission, resource reservation, execution lifecycle, evidence integrity/completeness, job cleanup and truthful results. Consumer projects own installers, migrations, compatibility, assertions, native services, installed-skill behavior and product-specific recovery. The CLI is a client; the transient runner is not a second scheduler. A disconnect never releases capacity. Public external callers and their lease API are deferred. Cooperating tools such as Mulgae may queue on an advisory named lock; Haepari never runs or observes their work (ADR-0017).

## Execution modes

Local and UTM macOS Jobs use managed execution. Automatic and manual are Job modes under the same ownership and safe-return path. Public external lease and linked continuation designs are retained in the [deferred contract](contracts/external-leases.md) and ADR-0014/0015; they are not v0.1.0 capabilities. Internal managed leases, generations, fencing and quarantine remain mandatory.

Advisory named locks are a separate, simpler coordination primitive, defined in the [lock contract](contracts/locks.md). They are FIFO grants that stay alive while the holder renews them, bounded by a maximum hold. They carry no execution permit and count toward no managed capacity or the global limit. Ordinary Mulgae reviews queue on `mulgae-review`.

## Modules and dependency direction

Use a small Go module with these conceptual packages. Directory names may change if boundaries remain intact.

| Package | Responsibility | May depend on |
| --- | --- | --- |
| `domain` | Job/resource state, identity, outcome and transition rules | Standard library |
| `application` | Managed admission, one scheduler, reserve/run/collect/clean up, cancel/wait/recover | Domain and narrow ports |
| `store/sqlite` | Transactions, migrations, event cursors, admission keys | Application ports, database/sql, selected driver |
| `artifact` | Contained immutable bundles and collection | Domain, filesystem ports |
| `runner` | Per-run process supervision and receipts | Domain, OS process interfaces |
| `adapter/local` | Local resource preparation and execution | Runner and resource ports |
| `adapter/utm` | UTM identity and `utmctl` control, DHCP address discovery, SSH operations | Resource ports, bounded subprocess execution |
| `transport/local` | Unix-socket API and blocking event delivery | Application services |
| `cmd/haepari` | CLI, daemon, runner entrypoints | Application wiring |

In the TASK-033 slice, `internal/managed` holds the domain rules and the SQLite ledger schema and queries, while `internal/store/sqlite` configures the connection. `internal/snapshot` implements sealed input bundles. `internal/controller` currently combines application scheduling, the Unix-socket transport, and local execution and settlement; `internal/client` implements the socket client, and `cmd/haepari` wires the CLI and foreground daemon. `internal/runner` now owns the independent local supervisor, gated workload exec and immutable receipts; `internal/platform` supplies Darwin boot/process observations. The controller keeps admission, collection, workspace cleanup and settlement. TASK-012 removes the earlier direct-child termination/outcome fixture scaffold; native runner and owned-worker fixtures now verify those boundaries. Shared runner schema/binding vocabulary belongs to managed, while platform owns one process-identity shape across Darwin and refusal builds. `internal/utm` now owns the TASK-013 host boundary and TASK-014 pinned SSH transfer/proof boundary. `internal/runner` shares its durable native supervisor with the transferred guest protocol; it has no permanent guest scheduler. TASK-015 joins these ports to production VM admission, phases and recovery with a durable original guest plan and a frozen per-Job runner artifact; TASK-016 qualifies the actual backend. The table names intended responsibilities rather than claiming a one-to-one mapping to current directories.

Dependencies point toward domain and application contracts. UTM names, AppleScript, SSH, skill paths, and Aquarium release rules do not enter the scheduler package. Avoid an in-process plugin ABI or a plugin marketplace in v0.1.0. Registered adapter commands are trusted local configuration, not executable hooks supplied by a submitted repository.

## Process and installation model

One Go executable provides the CLI, `daemon run`, and transient `runner` subcommands. A stable installed release runs the controller. The guest runner is the same tested release or an explicitly compatible, checksum-bound runner artifact; it travels with each job's sealed bundle instead of being preinstalled in the guest, so a Haepari update does not require changing the VM. Its identity is recorded in the result.

Default private state is `~/.haepari/`; `HAEPARI_HOME` may select an explicit absolute local path for an isolated instance. TASK-001 creates only the final state-root component; its parent must already exist. The root contains `control.sock`, `controller.lock`, `state.sqlite`, immutable `objects/`, owned `jobs/`, `client-audit.jsonl` and `client-audit.1.jsonl` (the bounded private client-header audit), and private diagnostics. Use mode 0700 for owned directories and 0600 for control/socket/database files where applicable. Output exports require an explicit destination. Do not place the database on a shared network filesystem.

An explicitly installed per-user launchd service may supervise the macOS controller. Linux service packaging is deferred. Foreground `daemon run` remains available for development. Service installation does not enroll a VM or copy credentials. Stable controller updates require a drained or reconciled instance; installing a candidate must not replace the controller currently orchestrating its test.

A process-level exclusive lock spans daemon lifetime. TASK-005 owns this lock; the TASK-001 bootstrap only refuses an existing socket. The daemon acquires the lock before opening or repairing the control socket and before dispatch. It does not kill a competing daemon. Socket peer ownership must be checked where supported; filesystem permissions remain mandatory. Same-user code execution is outside the isolation guarantee. Since v0.1.2 (TASK-050), on darwin the listener reads each accepted connection's `LOCAL_PEERCRED` credential and closes a connection whose UID differs from the controller's, including root through `sudo`, before reading any byte; other platforms report `path-permissions` ([observer contract](contracts/observer.md#peer-ownership)).

## Persistence model

Use SQLite with a pinned pure-Go driver, explicit transactions, foreign keys, a bounded busy timeout, WAL on a supported local filesystem, and FULL synchronous durability for control state. TASK-001 pins the Go toolchain and dependencies in `go.mod`; ADR-0001 records the choice. SQLite permits one writer at a time; keep transactions short and never hold one across a subprocess or network call. See [S4 and S5](sources.md).

| Logical table | Essential fields |
| --- | --- |
| `jobs` | ID, admission sequence, immutable spec/input/profile digests, mode, resource ID, lifecycle state, phase deadlines, workload outcome, terminal verdict, revision |
| `admissions` | Global admission sequence, request key, canonical managed digest, job ID, durable tombstone |
| `external_requests` (deferred) | Not created by the v0.1.0 storage contract |
| `external_executions` (deferred) | Not created by the v0.1.0 storage contract |
| `mutation_receipts` | Request-scoped operation key, input digest and original response; terminal replay without renewed authority |
| `resources` | Stable ID, kind, execution mode, adapter identity if managed, configuration digest, optional VM identity (UTM UUID, MAC address, SSH host key) and inert legacy automatic-stop field, capacity, availability, revision |
| `leases` | Resource ID, slot, managed job reference, generation, nonce, acquisition and settlement state |
| `runs` | Job ID, phase/run ID, runner protocol/artifact identity, boot identity, durable intent/start/exit references |
| `vm_power_transitions` | Victim/target resource and VM identities, exact revisions, target Job/lease and host-place claim, operation generation, stop/start intents and observations |
| `events` | Monotonic cursor, job/resource ID, transition type, bounded structured data |
| `artifacts` | Job ID, relative path, size, content digest, collection/completeness status |
| `evidence_retention` | Job/run/resource identity, protected owned paths, gaps, reason, recovery reference and disposal/re-collection receipts |
| `manual_sessions` | Private `managed_manual_sessions` projection: exact Job/install/backend identity, original prepare/await deadlines, preparation observations and adapter steps, stop/abort/legacy state, human completion and original receipt, terminal outcome |
| `schema_migrations` | Applied schema version and migration identity |
| `lock_requests` | Lock ID, request key, payload digest, holder label, requested queue seconds, FIFO sequence, state, queue deadline, and created, granted and ended timestamps |
| `lock_grants` | Request ID, grant ID, slot generation, liveness deadline, maximum-hold deadline, and the release, cancellation, expiry or forced-release receipt |

Indexes enforce unique managed request keys and one active occupant per resource slot. Mutation keys prevent conflicting replay. A resource generation advances when a new ownership grant is created, not merely when a client reconnects. The daemon can reattach the existing generation after restart. Row revisions protect configuration, manual completion, cancellation, and recovery races.

Before creation or migration, an existing store must contain the required core tables and columns for its recorded version. Missing mutation receipts, event ownership or other required core storage is uncertainty, not an empty history to recreate. Startup refuses that store without changing its surviving schema or version. New initialization and explicit version upgrades may create only storage not yet required by the recorded version; they cannot make a consumed request key reusable.

Managed admission references only already-sealed objects. If required input writing fails, there is no accepted request. If the transaction commits but the reply is lost, the request key recovers the same job. Garbage collection may remove an unreferenced abandoned staging object but must not remove objects reachable from accepted jobs.

TASK-006 stores `managed_admissions` separately from bulk Job/input/run/event payloads in schema version 4. Request keys and a monotonic global admission sequence survive payload retention. Immutable identity records bind the submitted digest, sealed input/object, original pinned resource revision, frozen environment profile and UTC admission time; live receipt fences remain current observations. A v3 migration backfills the original pinned revision rather than a later resource configuration. Small sealed manifests accompany new admissions for surviving-source comparison after purge. A migrated admission binds its absent manifest only from the verified original object, never from mutable source; retention refuses to tombstone such an object until that inventory is bound. Explicit unavailable-result tombstones carry no verdict, lease or capacity claims. Unexpected payload loss is storage uncertainty. TASK-012 owns bulk deletion, retained-object inventory binding before purge, unresolved-evidence guards and retention authorization; TASK-006 exposes no GC or purge command.

TASK-003 implements `objects/` as a private content-addressed store. Store initialization syncs the state root and its parent after creating `objects/`; sealing then syncs staged files and directories, renames the completed object and syncs `objects/`. It copies only caller-selected regular files through no-follow directory and file handles, and verifies source identity and content again after the copy. The source root and selected paths both reject known credential locations. A store-wide file lock prevents startup recovery from touching an active seal. For each orphan `.staging-*` directory, startup syncs an intent in `staging-cleanup.jsonl` before removal and then syncs completion; after interruption it finishes any pending intent, including one whose directory was already removed. An object manifest keeps the versioned selected-file tree digest separate from the optional Git base commit and explicit evidence class. Reopening an object verifies both the manifest and complete owned file inventory. TASK-033 binds the selected tree digest and object identity into durable local Job admission and checks queued inputs before a lease. A same-key retry compares surviving selected inputs against the sealed manifest even when other selected files are gone. The local scheduler reserves through the managed ledger, stages only sealed files in an owned workspace, commits a run claim before spawning, and verifies the owned process group has ended before collection. Collection opens required outputs through nonblocking no-follow directory handles; incomplete v1 collection preserves the workspace and quarantines the resource. V2 may clean up after positive absence in the original bound workspace when all existing evidence is collected; unknown identity, uncollected existing files or failed cleanup retain protection. See the [approved recovery policy](contracts/managed-transitions.md#epic-009-approved-recovery-delta-task-036). A missing sealed input or expired queued Job settles INCOMPLETE without a lease so the next queued Job can progress. A timer wakes the scheduler at the earliest persisted queue deadline even while the only slot is occupied. The result records separate workload, evidence and cleanup facts. A controller restart first moves unfinished occupied work to `reconciling` and blocks affected resources, then observes exact runner and phase receipts before dispatch. A matching live supervisor resumes observation under its original run deadline; consistent stopped work resumes durable settlement. Unknown execution keeps its lease and quarantine without another spawn.

TASK-008 upgrades the store to schema 6. Installation identity is persisted once under controller ownership, preserving the existing root-derived scope at first binding. Cancellation intents, cancellation-only revision edges and observed native outcomes have separate durable records. An owned executor gate serializes native outcome import and cancellation classification without holding a transaction around effects. Phase receipts may cross only the recorded cancellation edges with unchanged job/resource/configuration/slot/lease/run identity; unrelated revisions remain stale. Native exit is separate from process-group termination proof. An unproven termination retains occupancy and enters reconciliation; no restart path signals an unverified historical PID.

TASK-035 upgrades the store to schema 7. `managed_lock_requests` stores lock-scoped keys, FIFO sequence, original acquisition and immutable end receipts with grant/deadline fields; `managed_lock_slots` preserves generations independently of resource deletion. `managed_lock_clock` persists UTC highwater and the native wake marker, and `managed_lock_discontinuities` records startup/wake extension. Lock transactions apply observed discontinuity, due deadlines, command and FIFO handoff before commit; clock-only progress does not wake waiters. Advisory rows never increment managed occupancy, reserve a Job slot or create a workload run. The independent deadline worker subscribes before sweeping, sleeps until the nearest deadline or a commit, and checks the macOS wake marker at least once a second. Every valid lock mutation samples that marker inside its transaction before expiry; an unreadable clock fails closed. Read-only borrowed-grant inspection checks one page's installation, exact grant/generation, state and effective UTC deadlines without renewal or disposition effects.

Each successful lifecycle transaction broadcasts a new in-process generation. Wait and follow readers subscribe before reading a durable predicate or bounded page. The notification itself conveys no progress or result; unrelated commits do not reset a caller's fixed waiting deadline. Event cursor ownership, explicit purge floor, page and snapshot share one SQLite view. Job pages use permanent admission-sequence cursors with an upper bound and filter/installation scope; resource pages use ID order. Logs retain a bounded supervisor-drained file prefix and expose bounded exact byte pages through private no-follow file descriptors, with explicit truncation/replacement gaps. Bounded internal file checks drive active log followers without client status polling. Observer disconnection never changes cancellation, capacity or a Job result. The controller exposes this broadcast as a controller-wide change marker: an in-memory generation that advances once per counted broadcasting commit, with a random per-process epoch, read through `GET /v1/changes/wait` ([observer contract](contracts/observer.md#change-marker)). Every broadcasting commit is counted except a repeated VM power observation, which changes nothing observable; commits that bypass the broadcast never advance it.

## Scheduling

Each managed Job consumes one named resource unit. Local resources may expose several slots; UTM resources have capacity one. The controller-wide limit counts every reserved, active and unresolved managed occupation. Lock grants are scheduled FIFO per lock and never count toward it.

TASK-007 introduced identity-bound VM observations and historical power progress in private schema 5. The durable idle clock and old intent records remain readable. Current reservations never create power rows. Historical issued or uncertain claims remain protected until exact stored return/cessation evidence supports reconciliation; the controller never reissues a command. See the [current power ledger contract](contracts/managed-transitions.md#internal-vm-power-transition-ledger).

Within a resource select the earliest eligible admission. Across resources select the oldest eligible head under the global limit. Paused/quarantined resources do not block unrelated eligible heads, but unresolved occupants still consume their resource and global slots. Only managed resources and `kind: lock` resources are registrable in v0.1.0.

Managed lease acquisition and `queued -> preparing` commit atomically before any adapter effect. Replayed reservation returns its existing receipt. A VM reservation requires a fresh complete registered inventory and the selected VM exactly `started`; otherwise `vm_not_started` retains its original queue deadline without a lease or power intent. Unrelated physical running-VM count does not block a selected ready VM. Global/per-resource occupancy and unresolved historical power claims still fence reservations and configuration changes.

Managed leases span prepare, auto/manual execution, collection and cleanup. A job holding capacity can neither submit another job to the same installation nor block on a non-terminal job's progress (`wait`, `run`, or a followed event or log stream), including a job on another resource. See the [nested acquisition rule](contracts/managed-transitions.md#nested-acquisition).

There is no TTL takeover of active or uncertain managed work. Advisory lock grants are the only exception: they expire because they protect no Haepari-owned work. A timeout starts reconciliation. A never-started managed reservation can be cancelled only by proving no runner effect and invalidating its start authority.

Pausing prevents new dispatch; it leaves current work under its existing policy. A proven no-effect prerequisite failure for one registered VM pauses only that resource with reason `vm_unavailable` before its reserved Job returns capacity. The pause receipt links its successor resource revision to the Job's pinned configuration and lease; an existing quarantine is never downgraded. An explicit revision-bound resume re-enables only a paused, verified resource; it cannot clear quarantine. Changing a resource's VM identity, inert legacy automatic-stop field or executable adapter definition requires it to be idle with no pending/uncertain power transition and updates its revision. Previously accepted requests retain their resolved configuration identity; incompatible reconfiguration blocks them instead of silently selecting a new environment.

## Lifecycle and outcome model

The managed Job lifecycle is:

```text
queued -> preparing -> ready -> running ----------> collecting -> cleaning -> settling -> finished
                         |        |                     ^
                         |        +-> cancelling -------+
                         +-> awaiting_manual -----------+
queued -> finished                     (cancel, queue deadline, lost input or prerequisite)
preparing/ready -> collecting|settling (prepare failure, deadline or cancel)
any occupied phase -> reconciling      (interruption or unknown termination)
```

The [managed transition table](contracts/managed-transitions.md) is the complete, normative set; this diagram is a summary.

Manual mode performs preparation and declared setup/smoke commands before entering `awaiting_manual`. Every effectful failure moves toward collection and cleanup. A queued cancellation can finish without preparing the resource. An immutable prerequisite that is unavailable at admission rejects the request without admission and without consuming its key. A prerequisite lost, or sealed input found corrupt, after admission but before reservation finishes the job INCOMPLETE without a lease. Once effects are possible, uncertainty is retained until safe cleanup or quarantine is established.

Resource availability is `available`, `paused`, `recovering`, or `quarantined`; occupancy is recorded separately and results report the field as `resource_availability`. A job can finish INCOMPLETE with its resource quarantined. A successor cannot run until a separately requested recovery verifies the resource and restores availability.

Keep four facts separate:

- Workload outcome: pending, pass, fail, cancelled, timed_out, or inconclusive.
- Evidence completeness: complete, partial, or unavailable.
- Cleanup outcome: not_needed, verified, failed, or unknown.
- Final verdict: PASS, FAIL, CANCELLED, or INCOMPLETE.

The [authoritative decision table](contracts/managed-transitions.md#authoritative-final-verdict-decision-table) derives terminal verdicts. PASS requires a passed workload, complete required evidence, eligible required observations and verified cleanup. FAIL requires a known product/assertion failure with complete evidence and verified cleanup. Missing evidence, failed cleanup or required unobserved manual work makes the verdict INCOMPLETE while preserving a known failure separately. A reserved Job with proven no owned effect requiring cleanup may finish with `cleanup_outcome=not_needed` and return its capacity exactly once; its resource availability is preserved. Explicit cancellation is CANCELLED only after safe settlement; deadline expiry without a verified workload conclusion is INCOMPLETE. Unresolved process or VM power state remains protected from no-effect settlement. Terminal results never change after supplementary collection or resource recovery.

When collection fails but required guest evidence remains recoverable, stopping owned processes and deleting owned files are separate. A proven-terminated Job may settle INCOMPLETE and return occupancy while its VM remains quarantined with protected evidence references. Unproven termination stays reconciling. Resource recovery re-collects or explicitly disposes of protected evidence before cleanup and health verification; ordinary purge cannot erase it.

The [managed transition table](contracts/managed-transitions.md) specifies every active admission, phase, interruption, recovery, settlement and capacity mutation.

## Process and failure supervision

The runner records an exclusive run claim and durable spawn intent before invoking the workload, then records actual process/boot identity and an exit receipt. A repeated start with identical identity returns the original run; conflicting input fails. A crash in the intent-to-spawn window is ambiguous unless observed process/receipt evidence resolves it. Do not automatically re-execute it.

Launch a process group and implement bounded graceful termination, escalation, pipe closure, and receipt collection. A child that escapes the group cannot be assumed dead. Inspect the supported OS evidence and quarantine an affected resource if cleanup cannot establish safety. In a persistent VM guest, Haepari owns only the runner's session and process group; services that a workload installs through the guest's launchd, or leaves running by design, are workload state for the consumer's recipe, not a safety failure. `exec.CommandContext` by itself does not provide this process-tree contract; Go's default cancellation targets its associated process. See [S6](sources.md).

The implemented local runner uses an exclusive run lock, identity-bound immutable receipts and a gated separate-session trampoline. It streams directly to the bound output file and tracks discovered native descendants across session changes and reparenting. Discovery remains best effort under TASK-004; incomplete native evidence retains occupancy, and group absence alone proves no cleanup. The [runner receipt contract](contracts/resource-and-runner.md#runner-receipts) defines the exact current boundary. TASK-010 implements common phase settlement; TASK-011 implements startup reattachment and explicit local recovery. Installed development-service qualification remains a separate observed gate.

For guest workloads, SSH starts or reattaches a transient supervisor whose lifetime is independent of the SSH connection. It is not another scheduler. Use a qualified detached execution mechanism, record the mechanism and boot identity, and persist receipts in a contained guest run directory. Startup/read/cancel commands verify the job and resource generation. A cancelled SSH client never serves as proof that the remote workload stopped.

On daemon startup, block affected managed resources, inspect unfinished managed runs, reconcile known completion, collect evidence, and clean up.  Resume observation of an existing running supervisor when its identity is proven. Unknown state keeps the job `reconciling` with its occupancy retained and its resource quarantined; a verdict (INCOMPLETE) follows only recovery settlement, never a repeated workload. Independent healthy resources may resume after their own recovery checks.

Prepared guest recovery binds descriptor-observed volume UUID, file ID and creation time into new guest/control/recovery contracts, the native request and immutable host preparation evidence. Same-boot device/inode guards remain; a proven new boot requires matching persistent identity and original request/receipt/runner digests. Selected recollection can recover one retained Job while unresolved peers continue to block reuse. Partial export retains explicit original gaps and safe refusal diagnostics preserve error classifications. Historical records and native proof are never upgraded; see [ADR-0022](architecture-decision-records/0022-prepared-identity-and-scoped-recollection.md).

## Immutable artifacts and profiles

A submitted bundle explicitly lists its files and executable modes. Snapshot creation never follows unlisted host paths, reads credentials, or silently copies the complete home. A caller may package a selected dirty worktree, but the result binds actual bytes rather than claiming the base commit is the candidate.

An environment profile is a consumer-owned, frozen selection of components and expected inventory. Haepari records the job's profile digest but does not map profiles to VMs: a persistent VM holds whatever earlier jobs left, and the consumer's recipe establishes and checks its own starting state. The consumer resolves aliases, such as its default profile, before submitting, and the accepted request stores the immutable IDs it was given. Deduplication uses the submitted request's canonical digest, so an identical replay after a resource update returns the original admission. No queue execution downloads or resolves `latest`.

A `utm-macos` resource is one persistent, operator-owned UTM VM ([ADR-0018](architecture-decision-records/0018-persistent-vm-no-reset.md)). The operator starts and stops it. Haepari waits for its started observation, runs one Job at a time, removes only the Job’s owned files after evidence is safe, and leaves VM power unchanged. It never clones, restores, resets, deletes or edits the VM; what a workload changes elsewhere in the guest persists, and consumer recipes own their starting state and cleanup. The adapter controls UTM only through `utmctl`, as the [TASK-034 probe record](records/TASK-034-utm-probe.md) observed, and TASK-016 qualifies it against the installed backend. See [S1, S2, S3](sources.md).

When a consumer selects an optional migration scenario, the product recipe first establishes the prior supported environment in the VM, removing leftovers from earlier jobs as it needs. It then creates prior-version state, applies the target installation unit and verifies preserved behavior. Haepari does not intervene between those actions. A whole-system release profile may override several tools together; the default product job overrides only its selected component unit.

## Skill and configuration boundary

The following rich-profile guidance is optional consumer policy, outside Haepari F3 and first-release acceptance.

A skill is an identified complete directory, not just SKILL.md. A consumer lock records upstream identity, full tree digest, expected target, selected home, and relevant effective configuration. Paired skills can share the binary release or have an independent source pin. Consumer recipes enforce the appropriate native rule.

The queue does not become a global skill installer. It transports frozen payloads and invokes the consumer's guest installation/inspection recipes. A consumer may declare before and candidate inventories as ordinary result files. Optional recipes verify declared global and project discovery locations, stale files, duplicate names, and connection identities, then open a fresh product session for installed-behavior observation. Hash equality alone is installation evidence, not behavior evidence. See [S7](sources.md) for the external skill-directory concept.

## Security and authority

Haepari is a single-user scheduler, not an OS sandbox. Local jobs execute authorized commands with their configured privileges. UTM jobs gain isolation only to the extent that shared folders, networking, credentials, and host-side adapters preserve it.

Host-side adapter programs are registered by the operator, pinned, and outside project payload control. VM profiles default to no writable host home/source/skill mounts, no SSH agent forwarding, no inherited SSH configuration surprises, and an explicit known-hosts identity. Pass argument data via structured input files or a fixed validated runner protocol, never interpolate user strings into remote shell commands.

No job bundle contains host authentication files. Test credentials are separately provisioned inside the guest or supplied through a narrowly approved secret reference. A persistent VM holding test authentication requires explicit approval, private storage, and an expiration/reprovisioning policy. Secrets must not enter logs, evidence manifests, VM backups, request digests, or this design package. Offline tests are default; live endpoints and cost authority remain a consumer request property.

Nothing Haepari does undoes messages, repository pushes, external databases, or model charges. Consumers must use disposable endpoints and synthetic data or declare and authorize the external effects. SSH identity checks and local state isolation do not confer automatic network egress isolation. See [S8](sources.md).

## Result delivery and integration

The CLI submits once and waits on a blocking event stream with a durable cursor. Reconnection observes the same job. `make test-vm` maps the final verdict to a nonzero/zero gate result; inspect commands return successfully even when reporting failure. It prints the job ID early enough for a caller to reconnect.

Project-owned guest entrypoints never call `make test-vm` or re-enqueue themselves. The all suite is an ordinary host wrapper that submits only the consumer-declared suites in order using the same frozen candidate; there is no Haepari DAG language.

Aquarium consumes a release/capability handoff and owns its rollout. The controller never reads Sorage's database or Vault. Sorage transports implementation requests and returned evidence between project owners; it does not schedule VM work.

## Deferred external execution

ADR-0014 and ADR-0015 preserve the R2 proposal. It is post-v0.1.0, subject to B1/B2 re-entry criteria in the [deferred contract](contracts/external-leases.md). Ordinary Mulgae reviews queue on the advisory lock instead (ADR-0017). Provider-call rate limiting is not part of the active architecture.


## Durability and service supervision

Control records use SQLite WAL with `synchronous=FULL` on a qualified local filesystem, explicit transactions, and a tested driver/VFS. Seal external objects through private temporary files, content hash, file sync, atomic rename and parent-directory sync before committing references; record cleanup of orphan staging files. On darwin, open the store with `PRAGMA fullfsync=ON` and `PRAGMA checkpoint_fullfsync=ON`; TASK-004 records whether the pinned driver honors them, and if it does not, the power-loss durability claim is blocked. Kill tests do not prove power-loss durability. Backup only a quiesced consistent store. Unix socket paths use a bounded private root and startup checks for platform path limits; a long `HAEPARI_HOME` is rejected before bind.

**LaunchAgent configuration.** The development and release LaunchAgents run in the user's `gui/<uid>` domain with:

- `LimitLoadToSessionType=Aqua`
- `AbandonProcessGroup=true`

**Runner survival.**

- Runners start in their own session and process group, so launchd does not kill them when the controller exits.
- TASK-004 records an isolated one-shot launchd survival observation; TASK-011 verifies product restart reconciliation under the installed development service.
- `setsid` alone is not proof of survival from service-manager cleanup.

**Reattachment after restart.**

- The contract may reattach only a surviving runner with matching durable run/boot identity.
- Otherwise it records an interrupted execution, retains occupancy, and reconciles or quarantines.
- Transparent continuation is not promised.
- Because runners survive, stopping the controller to change global configuration does not by itself end local jobs.

**UTM host control.**

- It needs the logged-in Aqua session. UTM checks each `utmctl` call with TCC; in the TASK-034 probe every check passed without a prompt.
- UTM is controlled only through `utmctl`, from the `gui/<uid>` LaunchAgent. In the TASK-034 probe an ad-hoc-signed LaunchAgent ran every `utmctl` command it tried without an Automation prompt; this observation requires no signing certificate. The current distribution CLI embeds the stable identifier `io.rootkernel.haepari` and an Automation usage description before ad-hoc signing, so the same file can be transferred as a guest runner without app metadata. This packaging does not establish permission for a new installed candidate; TASK-016 must observe its exact service context. Haepari uses neither AppleScript, which raised an Automation prompt in the probe, nor UTM's data container, which was unreadable.
- Local scheduling and SSH guest execution have independent prerequisites.

**Host capacity.**

- A missing session or permission, or exhausted host VM capacity, is a temporary host-capability block. The cause is host-wide, so the controller pauses every `utm-macos` resource on this host with the reason recorded; queued jobs stay queued. The operator resumes them after restoring the capability.
- A VM whose job processes or cleanup Haepari cannot confirm is quarantined.

TASK-012 serializes seal-to-admission, export observation, purge and evidence recovery through the controller evidence fence; filesystem effects have tracked worker lifetime. Private descriptor-based reads and incarnation checks guard owned retained paths. Schema 9 journals purge and supplementary recovery separately from immutable terminal results. Recovery choreography supplies durable stages/deadlines while the backend supplies source ownership, collection, cleanup and readiness; TASK-015 adds the production authenticated VM backend. Its filesystem-worker receipt is separate from native workload termination. The separate TASK-012 fake guest backend remains test-only and invokes neither UTM nor SSH. [Artifact semantics](contracts/artifact-and-profile.md#implemented-delivery-and-retention-task-012) and the [F1 record](records/TASK-012-managed-core-freeze.md) define downstream boundaries.

TASK-015 keeps the frozen common ledger schema at 9. A VM future-run claim precedes guest preparation; immutable internal guest bindings and retirement intents survive event-prefix retention. The guest serializes each Job's filesystem and launch operations on an owned control inode. Before classifying an unobserved start as no-start, retirement permanently refuses further prepare/start delivery for that Job; an absent native intent alone is insufficient. A surviving supervisor uses the original run and phase deadlines. Complete, verified host evidence precedes guest deletion; unproven worker lifetime retains occupancy. Minimal control metadata remains outside the deleted Job directory to preserve recovery and delayed-request fences. See the [implemented VM boundary](records/TASK-015-vm-job-recovery.md).

## TASK-037 bounded transport and startup

The controller supplies an explicitly validated global startup limit to the
existing ledger. The host macOS guest limit remains a compatibility setting; VM power belongs to the operator. Readiness polling
precedes the guest run claim and consumes the admitted preparation deadline.
Prepared Jobs use the immutable owned-runner capability in
[ADR-0019](architecture-decision-records/0019-owned-runner-transport.md); frozen
native requests/receipts and the scheduler remain unchanged. Additive admission,
binding and bounded exchange-measurement events preserve compatibility and
candidate observability. Finished payload purge retains permanent replay facts;
a separately pinned read-only verifier supports completed-cleanup health after
payload removal or controller build changes. These mechanisms add no permanent
guest service, mutable shared binary or implicit installation.

## v0.1.1 relocation boundary

[ADR-0023](architecture-decision-records/0023-home-separation-and-relocation.md) selects an independent development home and an offline same-installation relocation. The [home and relocation contract](contracts/home-and-relocation.md) owns exact plans, persistent identity inventories, backup/WAL verification, the root-local durable journal, startup refusal during partial relocation and reverse-move limits. TASK-040 defines the contract and TASK-042 implements release v2/default-home support while preserving legacy saved-plan validation. TASK-043 implements the offline mover and pre-database startup guard; TASK-044 qualifies the exact packaged candidate within its recorded evidence and limits. The mover gives SQLite only verified private DB/WAL copies, preserving original sidecars and immutable ledger bytes. Observation of archived receipts follows verified history without granting old plans mutation authority. SQLite payloads and historical runner/results/receipts are not rewritten, and no second scheduler or path-alias service is introduced.

## Selected for v0.1.2 observer profile

[ADR-0024](architecture-decision-records/0024-observer-contract.md) selects a read-only observer contract for one same-user installation; the [observer contract](contracts/observer.md) owns its rules. TASK-047 implements optional attribution and private store schema 14 (`context-refs-v14`), TASK-048 implements the opt-in projections and active filters (`observer-reads/v1`) over the schema-14 partial indexes, TASK-049 implements the change marker (`controller-observation/v1`), and TASK-050 implements the observer profile (`observer-profile/v1`): the static Describe and operation-manifest documents and the pinned contract, embedded in the binary and copied into the release archive under `observer/`, together with the darwin peer check and the client-header audit. All of it is current. The audit is a private root file, `client-audit.jsonl` with one rotated predecessor `client-audit.1.jsonl` of at most 1 MiB each. It is mode 0600, never stored in SQLite and never passed through a ledger commit, so it cannot advance the marker; relocation carries it as an inventoried regular file. Every mutation stays local-only, the native envelope and frozen schemas do not change, and no TCP listener is added. Only the short-lived CLI reads `AQUARIUM_CONTEXT`; the controller, runner and workloads never see it.
