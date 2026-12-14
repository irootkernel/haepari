# Observer contract

Implemented in v0.1.2 by TASK-047–051. TASK-046 selected this contract, and [ADR-0024](../architecture-decision-records/0024-observer-contract.md) records the rationale. TASK-047 has delivered [attribution](#attribution) and `attribution/v1`, TASK-048 has delivered the [read projections and active filters](#read-projections-and-active-filters) and `observer-reads/v1`, TASK-049 has delivered the [change marker](#change-marker) and `controller-observation/v1`, and TASK-050 has delivered the [observer profile](#observer-profile), `observer-profile/v1` and the [event allowlist](#sensitivity-classification-and-event-allowlist); all of it is current behavior. TASK-051 added the reference caller's project ref, the skill guidance and the machine-readable help rows, and records the package qualification in [TESTING](../../TESTING.md#observer-qualification-task-051). TASK-052 prepared the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md) for Gul, Mulgae and project wrappers. The [roadmap](../roadmap.md) alone owns acceptance.

The shared vocabulary comes from "Aquarium interface set v1", Rev 1.5.1: Gul repository (`irootkernel/gul`), `docs/aquarium-interfaces/README.md`, commit `1e4a710`, read at `062c52b`. In this contract, "§" means a section of that document, and a D-number such as D52 means one of its Appendix A decisions. Haepari's requirements, architecture, contracts and ADRs remain the authority for Haepari behavior. [ADR-0024](../architecture-decision-records/0024-observer-contract.md#decision-record) keeps the approved decisions, and the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#10-interface-set-rev-151-reconciliation) keeps the D-01–D-26 dispositions.

## Scope and compatibility

- Every new field, flag, command and route is optional, capability-gated and inert when unused. Apart from the longer capability list, the [peer refusal](#peer-ownership), the one-way private schema-14 store upgrade on first open (see [storage](#storage)) and the larger `POST /v1/jobs` read limit, a controller used without them behaves as v0.1.1 does.
- `haepari.job/v1` and `v2`, the result schemas, `haepari.envelope/v1`, `haepari.observer/v1`, protocol version 1, the error codes and the exit table do not change. Job and lock read responses without an opt-in are byte-identical to v0.1.1. Stored request and spec bytes, receipts and digests do not change.
- The remote scope is read-only. Every mutation is `local_only` in the operation manifest.
- **Closed-consumer rule.** No field is added to the envelope, hello `data`, `ResourceStatus`, `LockReply`, or `LockList` pages or rows unless the caller opts in. Basis: Mulgae `027e31a` decodes all of these with closed decoders (`internal/adapters/haepari/client_darwin.go:58-134,631,690`; `strictjson/object.go:16-48`). V74 and V75 use a closed decoder of the v0.1.1 shapes as the older borrower against a page that mixes attributed and unattributed rows.
- **F3 is unchanged.** The reference wrapper passes its project ref only through `AQUARIUM_CONTEXT` on its `submit` child (see [project refs](#project-refs-and-the-reference-caller)). Its Make inputs, their defaults and the consumer input identity do not change.

| Combination | Behavior |
| --- | --- |
| v0.1.1 CLI, v0.1.2 controller | The older CLI never sends `context_refs` or the opt-ins and ignores `AQUARIUM_CONTEXT`. Every request behaves as before. |
| v0.1.2 CLI, v0.1.1 controller | Hello lacks the new capabilities. Explicit refs, `--attribution`, `--active` and `changes wait` fail after hello, before the operation request, with a stderr `UNSUPPORTED` issue and exit 2. Ambient-only refs are omitted with one stderr line, and the request proceeds unchanged. |
| v0.1.2 CLI, v0.1.2 controller | Refs are recorded and the opt-in reads return them. |
| Raw-socket caller, v0.1.1 controller | `jobs list` and `locks list` with `attribution` or `active` return 400 `INVALID_REQUEST`. `inspect?attribution=1` returns 200 with the legacy shape, because the query is ignored, so absent fields mean "unknown". `GET /v1/changes/wait` returns a plain-text 404 that is not an envelope. |

Every consumer, Gul included, sends `attribution=1` or `active=1` only after it sees `observer-reads/v1` in hello or Describe `capabilities`. It never infers support from a rejection, because `inspect` on an older controller ignores the query.

## Capabilities

Each implementing Task appends its capability to `managed.Capabilities()` and advertises it only once its surface is complete. Hello, `capabilities --json` and Describe share that list.

| Capability | Task | Covers |
| --- | --- | --- |
| `attribution/v1` | TASK-047 | The `context_refs` write carrier and its storage only |
| `observer-reads/v1` | TASK-048 | The `attribution=1` projection and the `active=1` filters |
| `controller-observation/v1` | TASK-049 | The change marker |
| `observer-profile/v1` | TASK-050 | Describe, operations, the peer check and the client-header audit |

The CLI checks the capability before sending `--context-ref`, `--attribution`, `--active` or `changes wait`. A missing capability returns a client issue with code `UNSUPPORTED`, retry `none` and a message naming the capability. It goes to stderr only, with or without `--json`, exits 2 and sends no operation request. This is the existing advisory-lock gating pattern (`internal/client/locks.go:18-26`, `cmd/haepari/main.go:241-260`, `cmd/haepari/main.go:267-272`).

## Attribution

Implemented by TASK-047; this section is current behavior.

### Carrier and validation

- `context_refs` is an optional array. On `POST /v1/jobs` it is a sibling of `spec` and `request_key`. On `POST /v1/locks/acquire` it is a sibling of the four `LockAcquireRequest` fields and is decoded outside that struct. It is the only stored carrier.
- The `Aquarium-Context` header is audit-only (see [client-header audit](#client-header-audit)). It is never merged or stored as attribution. This differs from §4.2 and §7.4, which name the header as the I1 carrier: closed frozen bodies plus a capability gate give explicit version behavior, and D9 makes headers advisory. Gul sends neither carrier. The [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#11-request-to-gul-init-05-e27) states the difference (G-18).
- Each element is a string that matches the §7.1 grammar and is at most 256 bytes. An array has at most 16 elements and no duplicates. `null` and `[]` are rejected; omit the field when there are no refs.
- Validation runs before the replay lookup and before any effect. A failure returns `INVALID_REQUEST` and consumes no request key. Haepari redacts nothing in refs.
- `POST /v1/jobs` alone raises its read limit from `1<<20+4096` to `1<<20+12288` bytes, adding 8,192 bytes for the largest refs array. The shared body limit for other routes and every existing per-field bound stay unchanged. The lock acquire limit is already `1<<20+4096` (`lock_body.go:18`) and fits 16 refs, so it is unchanged.

### Digests and replay

- Refs are outside the Job `CanonicalDigest` and `submitted_digest`, the sealed input and object digests, the lock payload digest (the unchanged four-field struct), receipts and request keys. Golden vectors show identical digests with and without refs.
- The first writer wins, and an original absence also counts as the first value. Replay or saved-key recovery with different, missing or reordered refs returns the original receipt. It is not a conflict and changes nothing.
- Submit and acquire replies keep their frozen shapes.

### CLI explicit refs

`submit`, `run` and `lock acquire` accept a repeatable `--context-ref <ref>`. The CLI checks in this order:

1. More than 16 `--context-ref` occurrences is a usage error, exit 2, before connecting.
2. Each value is checked against the grammar and the 256-byte bound. A failure exits 2.
3. Duplicates are removed, keeping the first occurrence, before sending, because the server rejects duplicates.

### Ambient context

Only the short-lived `haepari` CLI reads `AQUARIUM_CONTEXT`. The controller, runner and services never read it, and Haepari never passes it or any ref to a workload. This is the recorded exception to product independence (Q3, D13). The CLI applies these steps in order:

1. Count raw bytes before parsing; JSON whitespace counts. Ignore the whole value if it is set but empty, is over 4,096 bytes, is invalid UTF-8, is not exactly one JSON object (duplicate keys or trailing data included), has `v` other than the exact token `1`, or has `refs` missing, null or not an array. Keys match exactly, so `V` or `REFS` count as missing.
2. Ignore unknown top-level keys.
3. Drop bad elements individually.
4. Merge explicit refs first, then ambient refs, keeping the first occurrence.
5. Drop each unique ambient ref beyond the sixteenth slot.
6. Write at most one stderr line, immediately before the create request, when anything was dropped or ignored or the ambient refs are omitted. This applies in `--json` mode too, because the frozen envelope has no `warnings[]`. An invocation that ends earlier writes only its own error. The line never echoes the value or a ref.

Vectors: 4,095 and 4,096 bytes are parsed; 4,097 bytes is ignored as a whole. Export truncation does not apply, because Haepari forwards nothing to a workload or another carrier.

When hello lacks `attribution/v1`, explicit refs fail as described under [capabilities](#capabilities). Ambient-only refs are omitted with the single stderr line, and the request proceeds unchanged.

### Borrowed grants

A cooperating borrower that validates `HAEPARI_LOCK_GRANT` read-only, through `CheckLockGrant` or `locks list`, never calls `lock acquire`, so no lock record and no refs exist for it. If `haepari lock acquire` runs with `HAEPARI_LOCK_GRANT` set, the existing F1 refusal applies unchanged, with or without `--context-ref`: the controller rejects with `CONFLICT`, `LOCK_EXPIRED`, `NOT_FOUND` or `INVALID_REQUEST` (`internal/controller/locks.go:80-91`) and creates no record.

### Project refs and the reference caller

Haepari computes no ref, stores refs opaquely and accepts no raw path as a ref. Callers compute `aq:git:repo:<sha256>` over the canonical absolute path from `git rev-parse --path-format=absolute --git-common-dir`, and optionally `aq:git:worktree:<sha256>`. The path is canonicalized with `realpath(3)`, hashed as lowercase hex SHA-256 of the raw bytes, and checked against the §7.3 vectors.

`examples/project-test/host.py` and the `use-haepari` skill apply these rules:

- **Method.** Python standard-library `ctypes` calls libc `realpath(3)`: `libc = ctypes.CDLL(None, use_errno=True)`, `libc.realpath.restype = ctypes.c_char_p`, `buf = ctypes.create_string_buffer(1024)`, `libc.realpath(os.fsencode(path), buf)`, raising `OSError` on NULL. The skill documents the same method and names Node `fs.realpathSync.native` as an equivalent. It forbids `os.path.realpath`, Go `filepath.EvalSymlinks`, Node `fs.realpathSync` and `pwd -P` (§7.3).
- **Carrier.** For its `submit` child only, the wrapper sets `AQUARIUM_CONTEXT`. It starts with `{"v":1,"refs":[<project ref>]}`, parses the inherited value with the ambient rules above and appends its valid refs without duplicates, then exports the longest prefix that fits 16 refs and 4,096 bytes. If anything was dropped or ignored, it writes one stderr line (§7.5 export rule). The basis is §7.4 ("Only short-lived CLI invocations read it"), D13 and the §7.5 merge and export rules. The wrapper never uses `--context-ref`.
- **No worktree.** Outside a Git worktree there is no ref, which means "unknown", and the inherited value is left unchanged.
- **Failure is unknown.** Any failure while computing the ref makes it unknown: `git` absent, a non-zero or timed-out `git` (bounded at 5 seconds), a `realpath` or `ctypes` error, or an encoding error. The ref is then omitted, the inherited `AQUARIUM_CONTEXT` is left unchanged and the run continues. The computation catches its own exceptions, because `host.py:232-236` would otherwise turn an `OSError` into exit 2. It never refuses, changes or delays submission beyond that bounded attempt.
- **Never in the spec.** The wrapper never declares `AQUARIUM_CONTEXT` in the Job spec environment, which would put refs into the submitted digest (D11, §7.6).
- **Skill.** The skill gives the same rules. It allows `--context-ref` only when the caller requires the record and accepts exit 2 with no stdout envelope. Exit 2 is then either a usage error from an older CLI that lacks the flag, or a stderr `UNSUPPORTED` issue from a newer CLI on an older controller.

Results by combination: an older CLI ignores the variable and submits unchanged; a newer CLI on a controller without `attribution/v1` omits the ref, writes one stderr line and submits; a newer CLI on a newer controller records the ref. `host.py` reads stdout only and uses stderr only to report a failure (`host.py:44-52`). Older controllers and historical records omit the field, and a consumer never shows an absent ref as an empty project.

### Native refs, limits and retention

- Job and resource IDs match `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`, and lock request IDs are 32 hexadecimal characters, so both fit §7.1. An `aq:haepari:lock-request:*` ref is never displayable. Haepari emits no native refs in v0.1.2.
- Limits: the CLI takes at most 16 occurrences of at most 256 bytes each; a body carries at most 16 elements of at most 256 bytes each, with no aggregate bound beyond that; the ambient variable is at most 4,096 raw bytes. Mulgae sends at most 14 explicit refs plus its project and run refs (D37).
- Refs are stored with the admission or lock record, survive purge with the admission tombstone and are never backfilled.

### Storage

Private store schema 14, migration identity `context-refs-v14`:

```sql
CREATE TABLE managed_context_refs(owner_kind TEXT NOT NULL CHECK(owner_kind IN ('job','lock')), owner_id TEXT NOT NULL, refs_json BLOB NOT NULL, PRIMARY KEY(owner_kind, owner_id));
CREATE INDEX managed_jobs_unfinished ON managed_jobs(id) WHERE state != 'finished';
CREATE INDEX managed_lock_requests_active ON managed_lock_requests(sequence) WHERE state IN ('queued','granted');
```

- A refs row is written only in the creating transaction and only when refs exist, as a canonical JSON array in merged order. It is never updated or backfilled.
- The relocation schema checks accept version 14, its integrity check and the new table, and the logical digest covers the new DDL and rows.
- Historical `request_json`, `spec_json`, receipts and digests are unchanged.
- The upgrade is one-way. v0.1.1 refuses schema 14, and there is no automatic downgrade ([operations](../operations.md)). TASK-051 tested the upgrade with a store created by the v0.1.1 package built at `cc50d76`: the identity tables stayed byte-identical, unopted outputs were unchanged, no refs were invented, and v0.1.1 then refused the store without changing it ([TESTING](../../TESTING.md#observer-qualification-task-051)).

## Read projections and active filters

Implemented by TASK-048; this section is current behavior.

- **Opt-in.** `attribution=1` applies to `GET /v1/jobs`, `GET /v1/jobs/{id}` and `GET /v1/locks`. Without it, responses are byte-identical to v0.1.1. The parameter is declared in the pinned contract's request descriptors, never as a manifest key.
- **Query grammar.** `attribution` and `active` each accept only the literal `1`, exactly once. `0`, `true`, an empty value or a repeated key returns `INVALID_REQUEST`. `jobs list` and `locks list` already reject unknown keys. On `inspect`, only `attribution` is parsed and validated; other keys stay ignored as today; only an `attribution` value other than a single `1`, which v0.1.1 ignored, now returns `INVALID_REQUEST`. A pair the query parser cannot read, such as one containing `;` or an invalid escape, is still skipped, so it cannot select the projection.
- **CLI.** `--attribution` (`jobs list`, `inspect`, `locks list`) and `--active` (`jobs list`, `locks list`) require `observer-reads/v1`. `jobs list --active` with a non-empty `--state` is a usage error, exit 2, before connecting. `inspect` takes `--json` and `--attribution` after `<job-id>` in either order, each at most once; an empty or `-`-prefixed `<job-id>` is a usage error. Without `advisory-lock/v1`, `locks list` keeps its existing refusal whatever the new flags.
- **Placement.** Job list entries and inspect `data` gain siblings of `receipt`: `suite`, omitted when empty, and `context_refs`, omitted when absent and never `[]`. `suite` comes from the preserved `managed_admissions.spec_json`, so both fields survive purge. Only `locks list` rows gain `context_refs`. `LockReply.current` on acquire, wait, claim, renew, release and cancel never carries refs. Stored `request_json` is unchanged.
- **Reuse inventory.** Every serialization of `LockRequest` keeps the v0.1.1 type: `LockList` rows on `locks.list` without the opt-in, `LockReply.current` on acquire, wait, claim, renew, release and cancel, the internal `InspectLockRequest`, the ledger and client borrower checks (`CheckLockGrant` walks the legacy page), the CLI, which prints `data` verbatim, and stored `request_json`. Only the opted-in `locks.list` page uses the attributed row, which embeds the legacy row and adds `context_refs` after its fields.
- **Filters.** `jobs list --active` and `active=1` match every state except `finished`. The filter combines with `resource`; combined with a non-empty `state` it returns `INVALID_REQUEST`, while an empty `state=`, which the client sends for no filter, stays no filter. `locks list --active` and `active=1` match `queued` and `granted`, and combine with `lock`. One `active` meaning on both lists returns current rows in one bounded page sequence, and each row's `state` already separates holder from waiter.
- **Narrowing.** Single-state lock paging, proposed at registration, is not delivered, because no consumer needs it. Gul's client sends no lock filter, and Mulgae sends only `lock`, `cursor` and `limit`.
- **Cursors.** The page cursor binds the row filters `resource`, `state` and the new `active`. It does not bind `attribution`, which is a per-request projection flag. A cursor reused with different filters returns `INVALID_REQUEST`, so one walk may switch `attribution` but not `active`. Legacy cursors keep their exact bytes because `active` is omitted when false. Limits (1–100, default 50), the Job page byte budget, which counts the projected entry, and ordering (admission or request sequence) are unchanged. A page after `more: true` may be empty when the remaining current entries ended between requests: it is `{"jobs":[],"more":false}` for Jobs and a lock page with `"requests":[]` and no `more` key. A walk keeps the upper bound that its first page fixes, the highest admission or lock request sequence at that moment: rows created after the first page are outside the walk, so a consumer finds them in its next walk, and the change marker signals them. Cursors stay valid across epochs.
- **Scan cost.** The active walks name the schema-14 partial indexes with `INDEXED BY`, so a missing index fails the statement instead of scanning history. The Job walk drives from `managed_jobs_unfinished` and looks up each admission by `job_id`; the lock walk is a `sequence` range on `managed_lock_requests_active`. The queue position of a queued Job uses the same Job index on every Job page, the legacy page included, so it costs current Jobs, not ended history; its value and the legacy wire are unchanged. Legacy pages therefore depend on that index too; every ledger open re-ensures both indexes. The unfiltered and state-filtered walks keep the v0.1.1 statement. The plans, checked with `EXPLAIN QUERY PLAN` before and after `ANALYZE` over a fixture of 10,001 ended Jobs and 10,002 ended lock requests, are recorded in [testing](../../TESTING.md). There is no DDL change.

Opted-in `jobs list` entry, abbreviated:

```json
{"receipt":{"job_id":"<job-id>","job_state":"running","resource_id":"macos-main"},"suite":"vm","context_refs":["aq:git:repo:<64 lowercase hex>"]}
```

Opted-in `locks list` row, abbreviated:

```json
{"lock_id":"mulgae-review","holder":"mulgae","state":"queued","sequence":42,"slot":-1,"queued_at":"<UTC time>","context_refs":["aq:git:repo:<64 lowercase hex>"]}
```

## Change marker

Implemented by TASK-049; this section is current behavior.

- **Route and query.** `GET /v1/changes/wait`, envelope operation `changes.wait`. `after` is required: `none`, or `^[0-9a-f]{32}:(0|[1-9][0-9]{0,19})$` with the generation at most 2^64−1. `timeout` is optional: a Go duration from 0 to 60 seconds, default 25 seconds, where `0` means an immediate read. Each key may appear once, and no other key is accepted. Any violation returns `INVALID_REQUEST`.
- **Wire.** The native envelope: `{"schema":"haepari.envelope/v1","operation":"changes.wait","ok":true,"data":{"epoch":"<32 lowercase hex>","generation":<uint64>}}`. `data` has exactly those two keys. The [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#11-request-to-gul-init-05-e27) asks Gul to unwrap `data` and apply the R1-36 grammar to it (G-01).
- **Epoch.** 128 bits from `crypto/rand` per controller process, as lowercase hexadecimal. It is not persisted.
- **Generation.** An in-memory uint64. It is 0 when the ledger opens in a process and increases by exactly one per counted ledger commit. Every successful broadcasting ledger commit is counted except a VM power observation that repeats the previous observation's power, configuration revision and VM UUID (D-CO-12). Such a commit changes nothing in the read subset; it still wakes internal subscribers but does not advance the marker, and a wait absorbs that wake and keeps its deadline. Commits that do not broadcast are listed under write paths and never advance the marker. Startup commits (interrupted-Job marking, installation binding, the lock startup discontinuity and startup reconciliation) run before the server accepts connections, so the first value a client sees is usually above 0. Consumers never assume a starting value and never compare generations across epochs.
- **Spurious advances.** The marker may advance without a change visible in the read subset. A wake or startup discontinuity commit advances it by exactly one even when no lock is granted. A wake that extends a granted lock's `liveness_deadline` is a real change. The first VM power observation of a resource, and one whose power, configuration revision or VM UUID differs from the previous one, advance the marker once without a change visible in the read subset.
- **Clock-only progress.** Deadline passage with no due work, high-water-only updates and sweeps that change nothing do not advance the marker. A granted lock that is not yet due, held for at least five sweep periods, leaves the generation unchanged.
- **Write paths.** Writes visible in the read subset go through the broadcasting ledger commit and the increment. TASK-049 audited every commit. These do not advance the marker, and none changes the read subset:
  - store initialization and migration, which run before the ledger exists;
  - the accepted-configuration commit, before the socket is published;
  - lock sweeps that change nothing, which write only the clock high-water and wake marker;
  - the VM inventory read, a read-only transaction;
  - the repeated VM power observation above, which broadcasts without counting.

  Reads of the read subset perform no writes and never advance the marker.
- **Semantics.** `after=none` returns the current marker immediately; `timeout` is still validated. `after=E:G` returns immediately if `E` differs from the current epoch or `G` is lower than the current generation. If both are equal, the request waits for an advance, the timeout, request cancellation or server close. A timeout returns 200 with the unchanged pair, never `WAIT_TIMEOUT`. The same epoch with `G` above the current generation returns `INVALID_REQUEST`.
- **Implementation constraints.** The generation increment and the broadcast channel swap happen in one critical section after the transaction commits. The handler reads the generation and channel atomically. The wait opens no SQLite transaction, because the ledger has one connection. It returns on request cancellation and on server close. No HTTP write timeout shorter than 60 seconds is added.
- **CLI.** `haepari changes wait [--after none|<epoch>:<generation>] [--timeout <duration up to 60s>] --json`. Defaults are `--after none` and `--timeout 25s`; `--json` is required. It needs `controller-observation/v1`. Exit 0 for any marker, including an unchanged one; exit 2 for a usage error, `INVALID_REQUEST` or `UNSUPPORTED`; exit 6 for storage or transport failure, for a reply whose marker data is invalid (with empty stdout) and for SIGINT or SIGTERM cancellation. The client bounds the wait request at its timeout plus 5 seconds; the `hello` that precedes it is not bounded, as for every command.
- **Nested callers.** Allowed under `HAEPARI_PARENT_CONTEXT`. The call carries no Job identity or progress authority, and its timeout is bounded. Job wait and follow keep their nested rejection.
- **Consumers.** Keep at most one wait in flight. List and event cursors outlive an epoch. After a fault, call `after=none` right after reconnecting; if the epoch changed, take a fresh snapshot.
- **Non-goal.** `haepari.observer/v1`, Job wait and Job follow do not change. The marker carries no data and no history, and it is neither progress nor authority. The rule against status polling (HP-REQ-014) stays.

Example: a consumer reads the baseline marker `E1:41`, then takes a snapshot. A commit during the snapshot makes the marker `E1:42`, so `wait after=E1:41` returns `E1:42` immediately and the consumer reads again. After a controller restart, `wait after=E1:42` returns `E2:<G'>` immediately, where `G'` is whatever the new process reached, and a full resynchronization follows.

## Observer profile

Implemented by TASK-050; this section is current behavior.

### Read subset and manifest

The controller serves 24 `/v1` routes: the 23 existing routes plus `GET /v1/changes/wait`. It also serves `GET /aquarium/v1/describe` and `GET /aquarium/v1/operations`, which are not manifest entries.

The manifest is `aquarium.operation-manifest/v1`, with `api` `/v1` and absolute paths. The manifest root has exactly `schema` (`aquarium.operation-manifest/v1`), `tool` (`haepari`), `api` (`/v1`), `operations` and `errors`. It has 29 entries, each with a unique method and path, and each id is the native envelope `operation` name. Each entry has exactly the keys `id`, `method`, `path`, `class` and `remote`, then `blocking` (only when true) and `effects` (`doctor` only), then `body` (`none` on GET, `json` on POST) and `response` (`json`). It never has `actor`, `idempotency`, `shape` or `operation`. No extension key appears in an entry or in the error table; opt-ins, filters and native `retry` live only in the pinned contract and in this document.

Remote reads (`class: read`, `remote: true`):

| Id | Route | Note |
| --- | --- | --- |
| `resources.list` | `GET /v1/resources` | |
| `resource.inspect` | `GET /v1/resources/{id}` | |
| `jobs.list` | `GET /v1/jobs` | |
| `inspect` | `GET /v1/jobs/{id}` | |
| `events` | `GET /v1/jobs/{id}/events` | Page form |
| `locks.list` | `GET /v1/locks` | |
| `changes.wait` | `GET /v1/changes/wait` | `blocking: true` |

The follow stream, `events` with `follow=1`, is declared only as the Describe `events[]` entry `{"mode":"ndjson","scope":"resource","path":"/v1/jobs/{id}/events"}`.

`local_only` entries, all with `remote: false`:

| Id | Route | Note |
| --- | --- | --- |
| `hello` | `GET /v1/hello` | |
| `resource.register` | `POST /v1/resources` | |
| `resource.update` | `POST /v1/resources/{id}/update` | |
| `resource.remove` | `POST /v1/resources/{id}/remove` | |
| `resource.recover` | `POST /v1/resources/{id}/recover` | |
| `resource.pause` | `POST /v1/resources/{id}/pause` | |
| `resource.resume` | `POST /v1/resources/{id}/resume` | |
| `doctor` | `GET /v1/resources/{id}/doctor` | `effects: ["active-probe"]` |
| `operator.projection` | `GET /v1/operator/projection` | The whole path; the queue position comes from `jobs.list` |
| `logs` | `GET /v1/jobs/{id}/logs` | |
| `artifacts` | `GET /v1/jobs/{id}/artifacts` | |
| `submit` | `POST /v1/jobs` | |
| `cancel` | `POST /v1/jobs/{id}/cancel` | |
| `manual.complete` | `POST /v1/jobs/{id}/manual/complete` | |
| `purge` | `POST /v1/jobs/{id}/purge` | |
| `job.recover` | `POST /v1/jobs/{id}/recover` | |
| `wait` | `GET /v1/jobs/{id}/wait` | `blocking: true` |
| `lock.acquire` | `POST /v1/locks/acquire` | |
| `lock.wait` | `GET /v1/locks/requests/{id}/wait` | `blocking: true`; claims and renews |
| `lock.cancel` | `POST /v1/locks/requests/{id}/cancel` | |
| `lock.renew` | `POST /v1/locks/grants/{id}/renew` | |
| `lock.release` | `POST /v1/locks/grants/{id}/release` | |

Verification:

- **Parity.** A test maps the two wildcard action routes to their accepted actions, builds the expected set from the route table and compares it with the embedded manifest. It asserts unique ids, unique method and path pairs, `local_only` implies `remote: false`, `body` and `response` on every entry, closed keys and exactly seven reads. A behavioral probe sends every entry a side-effect-free request and asserts that the envelope `operation` equals the id, with row counts unchanged.
- **Gul reader check.** Gul's `internal/` packages cannot be imported, so the check copies the reader. It runs `git -C <gul> archive <named commit> go.mod go.sum internal/cockpit/contracts internal/cockpit/anchors internal/domain api/generated/go` into a disposable directory outside both repositories. A probe test in that copy builds the contract index as Gul's Haepari observer loader does, with the candidate contract as the document, so `#/$defs/envelope` and `#/$defs/change_marker` must resolve. It then runs `ReadManifest` and `ReadDescribe` on the candidate bytes with `GOPROXY=off GOTOOLCHAIN=local`. Gul is never modified, and the copy is deleted afterwards. TASK-051 repeated the check on the packaged observer files with Gul `062c52b`: the reader built, and `ReadManifest`, `ReadDescribe` and `VerifyAPIPin` accepted the bytes ([TESTING](../../TESTING.md#observer-qualification-task-051)). Because the reader built, the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#9-conformance-statement-and-gul-reader-result) reports the result as a producer-run probe, not consumer verification, which Gul:E27-T1 owns.
- **Static files.** The canonical bytes are `internal/controller/observerprofile/haepari-observer.schema.json` (contract) and `internal/controller/observerprofile/operations.json` (manifest), embedded with `go:embed`. `build/release.sh` copies them to `observer/haepari-observer.schema.json` and `observer/operations.json` in the archive, and the package qualification test checks them. The packaged tree verifier needs no change, because it checks every archived file against `SHA256SUMS`.

### Error table

The manifest root `errors[]` uses only the keys `code`, `http_status`, `action_class` and `retryable`. It covers the codes that a profile-conformant request to a remote read can produce: the three protocol headers present, no parent-context or lock-grant header, only contract-declared query parameters, and an uncorrupted store. It also covers the stored-record corruption rows described below. The same rows classify `haepari.observer/v1` stream `error` records by code; `http_status` does not apply there.

| code | http_status | action_class | retryable | Native `retry` |
| --- | --- | --- | --- | --- |
| `INVALID_REQUEST` | 400 | `fix_request` | false | none |
| `PROTOCOL_UNSUPPORTED` | 400 | `incompatible` | false | none |
| `NOT_FOUND` | 404 | `target_missing` | false | none |
| `RESULT_UNAVAILABLE` | 400 | `empty` | false | none |
| `RECOVERY_BLOCKED` | 409 | `operator_repair` | false | none |
| `STORAGE_UNAVAILABLE` | 503 | `unavailable` | false | reconcile |

- The `unavailable` row follows D52: Gul maps observer-read `STORAGE_UNAVAILABLE` by action class. The native wire is unchanged, and no new code or exit is added.
- `errors[]` applies to the whole manifest, so these classes also cover local-only mutations. That is harmless, because those operations are never routed.
- The controller maps every unclassified read error to `STORAGE_UNAVAILABLE`.
- `WAIT_TIMEOUT` is absent, because `wait` and `lock.wait` are local-only and `changes.wait` never returns it. There is no `binding_lost` code.
- Describe and operations read no durable state: the installation id is held in memory and the bytes are embedded. They can fail only with `PROTOCOL_UNSUPPORTED`.
- `error.message` is local-only untrusted text.

**Stored-record corruption.** A stored record that fails validation can also surface through unchanged F1 mappings: `INVALID_REQUEST` from the closed result decoder, `UNSUPPORTED` from an unknown result schema, and `RESOURCE_BUSY` from an empty `result_json`. `UNSUPPORTED` and `RESOURCE_BUSY` are not table rows, so Gul's §2.4 unknown-code rule classes them `operator_repair`. Corruption that surfaces as `INVALID_REQUEST` is misclassified as `fix_request`; this is a known limitation. `RECOVERY_BLOCKED` stays in the table although only stored-record validation produces it on a remote read, for example a failed supplementary-evidence decode on `inspect`; Gul's unknown-code rule would give the same `operator_repair`, and the table-equality test excludes this one row explicitly. The test that the table equals the implemented mapping covers profile-conformant requests plus the pinned fault below.

**Real fault mode.** The pinned recipe is a test-harness step for an isolated, disposable root only. It is never run against a registered, shared or system installation; Gul never opens tool databases (§11), and the E27 isolation rules apply.

1. Use an isolated root with `umask 077` and stop its controller.
2. Run `sqlite3 <root>/state.sqlite "UPDATE managed_jobs SET result_json=CAST('{' AS BLOB) WHERE id='<finished job>'"`.
3. Restart the controller.

Expected: `jobs.list` and `inspect` both return 503 `STORAGE_UNAVAILABLE` with `retry: reconcile`. If startup refuses the store, use the write-while-running fallback; the controller starts on this store, so the fallback is not needed. The non-destructive alternative, another process holding an exclusive SQLite lock past the 5,000-millisecond busy timeout, is not tested. The controller integration suite tests the recipe; TASK-051 observed it on the packaged v0.1.2 candidate binary ([TESTING](../../TESTING.md#observer-qualification-task-051)), and the [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#8-fault-mode-k5-4) states it.

### Describe, contract and digests

`GET /aquarium/v1/describe` is served bare, without the envelope, under the same header rule as other routes:

| Field | Value |
| --- | --- |
| `schema` | `aquarium.describe/v1` |
| `tool`, `tool_version` | `haepari`, the product version |
| `instance_id` | The persisted `installation_id` |
| `peer_check` | `uid` on darwin, otherwise `path-permissions` |
| `protocol_version` | `1`, at the root |
| `manifest` | `/aquarium/v1/operations` |
| `api` | `[{"base":"/v1","contract":"json-schema-2020-12","digest":"sha256:<hex>","envelope":"haepari.envelope/v1"}]` |
| `events` | `[{"mode":"wait","scope":"tool","operation":"changes.wait"},{"mode":"ndjson","scope":"resource","path":"/v1/jobs/{id}/events"}]` |
| `required_headers` | The three protocol header names |
| `capabilities` | The hello list (12 names in v0.1.2) |
| `content_origins` | `[]` |

Describe itself is not pinned. `tool_version` does not identify the built artifact; only the commit and the binary sha256 do.

- **Contract.** A single-file JSON Schema 2020-12 document with internal `#/$defs` references only; the logical root and the entrypoint are the same file. It covers the envelope, the seven read responses, the observer records, the change marker and the request query parameters, including `attribution` and `active`. Its `$defs` reuse Gul's draft names (`envelope`, `error`, `observer_record`, `change_marker`) where the shapes match. `api[].digest` is the sha256 of the exact file bytes. Gul's single-file vector (`{}`) is tested; the bundle form does not apply.
- **Manifest pin.** The manifest is static embedded bytes with no installation-specific values. It has its own sha256 over the served bytes, whitespace included, and the error table is inside it.
- **Test.** Served bytes equal embedded bytes, the archive copy and the recorded digests.

| Pinned document | sha256 |
| --- | --- |
| `haepari-observer.schema.json` | `sha256:7be9c08bb512b46105698c5b6161510f1b951e8fb6f268ffc45d21f9453dd32e` |
| `operations.json` | `sha256:de59765f090eae3696db8a2a52d0a987f41eedf80040c460502e1a131a87caa4` |

### Headers and bootstrap

Describe and operations require all three protocol headers; there is no new exception, and hello keeps its exception for the version range alone. `X-Haepari-Protocol-Min` and `X-Haepari-Protocol-Max` carry the registered inclusive range, which is 1 to 1 (Gul's half-open `[1,2)` gives Min 1 and Max 1). `X-Haepari-Protocol` is `managed-execution/v1`. Socket requests use `Host: localhost`. The [consumer handoff](../handoffs/v0.1.2-observer-consumers.md#11-request-to-gul-init-05-e27) asks Gul to record the headers in its §2.3 Haepari mapping (G-12).

Bootstrap from the registered values alone:

1. Connect to `<realpath(root)>/control.sock`. The socket path must fit in 103 bytes.
2. The observer checks the peer UID.
3. Read Describe. Check `instance_id` against the pin, `protocol_version` against the registered range and the contract digest.
4. Read operations and check the manifest digest.
5. Call `changes.wait` with `after=none`.
6. Take the snapshot reads.
7. Enter the wait loop with `timeout=25s`.

Hello is optional.

### Installation identity

- `installation_id` is created at the first controller start on an empty root as `local-` plus the first 16 hexadecimal digits of the sha256 of the absolute root path, then persisted. It survives restart and relocation ([home and relocation](home-and-relocation.md)). Schema-5 roots keep their earlier id.
- It appears as Describe `instance_id` (no hello needed), in hello and on the `locks list` page.
- A store that is wiped and recreated at the same path gets the same id. Consumers detect this through the epoch change and a full resynchronization.
- It is an opaque pin, not an authenticator. It is not secret, but it can confirm a guessed root path, so Gul decides whether to display it. Consumers never recompute it, because after relocation it no longer equals the hash of the current path. Gul always pairs it with the registered root. A manually copied root gives two installations with one id; relocation is the only supported move.
- Root selection and installation identity do not change.

### Peer ownership

- **Mechanism.** On darwin only, the listener wrapper reads `LOCAL_PEERCRED` through `unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)` on the accepted connection. It requires `cr_version == XUCRED_VERSION`, then compares the peer UID with `os.Getuid()`, the identity that the root and ownership checks already use. Haepari is never installed setuid. Other platforms get no peer check and report `path-permissions`; Linux runtime qualification is deferred. Unsupported platforms are tested through a darwin seam; no Linux build is run.
- **Refusal.** A mismatch or an unreadable credential closes that connection before any byte is read, and `Accept` continues with the next connection. There is no envelope and no per-connection log. `Accept` propagates only the underlying listener's errors, unchanged, so closing the server still ends serving with `nil`. File modes and the owner-checked root remain mandatory.
- **Behavior change.** Different-UID callers that the file modes let through, such as root through `sudo`, are refused. This conformance tightening follows the architecture's existing peer-ownership requirement and is approved under the EPIC-011 execution envelope. The [F1 record](../records/TASK-012-managed-core-freeze.md#epic-011-approved-f1-delta) lists it. The v0.1.2 release notes state it.
- **Evidence.** A real Darwin socket reads the same-UID credential. An injected credential reader shows a foreign UID refused and a read error refused, each followed by a same-UID `hello` that succeeds on the same server, and a clean close ends serving with `nil`. No real cross-user connection is attempted; [DF-013](../deferred-feedback.md#df-013-live-foreign-uid-peer-refusal) records that boundary.

### Client-header audit

The client-context headers of §4.2 are advisory (D9). The controller records them for audit; they grant and restrict nothing.

- **What is recorded.** Only requests that carry at least one of the 11 §4.2 headers, matched by canonical name: `Aquarium-Client`, `Aquarium-Actor`, `Aquarium-Actor-Via`, `Aquarium-Principal-Ref`, `Aquarium-Request-Id`, `Aquarium-Origin`, `Aquarium-Shell-Origin`, `Aquarium-Auth-Strength`, `Aquarium-Step-Up-At`, `Aquarium-Passive-Read` and `Aquarium-Context`. Other `Aquarium-*` names and `Idempotency-Key` are neither recorded nor a trigger. Absent headers mean a local caller, and no line is written. Malformed headers are not refused and never change the response.
- **Line format.** One compact JSON line per request: `{"schema":"haepari.client-audit/v1","at":"<UTC RFC 3339 seconds>","operation":…,"method":…,"status":…}`, followed by the present headers as top-level canonical-name keys in §4.2 order. A header value is stored only if it is valid; an invalid or duplicated header is stored as `"invalid"`. A valid `Aquarium-Context` is stored as `{"count":<number of refs>,"sha256":"<hex of the raw value>"}`, never as its refs.
- **Operation and method.** `operation` is the manifest id of the matched route, `describe` or `operations` for the profile routes, or `unknown` when no route or wildcard action matches. A gate refusal keeps the route's id with status 400, although its envelope says `handshake`, and an uncleaned path that the router redirects keeps the id of the route it cleans to, with status 307. These values are audit labels, not envelope names. `method` is `GET`, `HEAD`, `POST` or `"invalid"`.
- **Validity.** Each header must appear once and match its §4.2 grammar. `Aquarium-Context` holds 1–16 references of the [attribution grammar](#carrier-and-validation), separated by `,` with one optional following space, at most 4,096 bytes in total; duplicates are valid and `count` counts elements. `Aquarium-Step-Up-At` is valid only when `Aquarium-Auth-Strength: step-up` is present once. `Aquarium-Passive-Read: 1` is valid only on `GET` or `HEAD` to one of the seven manifest reads; on Describe, operations and local-only routes it is `"invalid"`.
- **Status.** The first status of 200 or above, as written. `Write`, `Flush` and `FlushError` imply 200, and so does a handler that returns without writing while the request is live. For a stream or a blocking read, the line is written when the status is written. A client that disconnects before any status leaves no line.
- **Size.** Every value is grammar-bounded or replaced by `"invalid"` and needs no JSON escaping, so a line is at most 1,154 bytes for every input (1,144 with every header valid at its maximum). A line above the 4 KiB cap is dropped, not truncated; no input reaches it.
- **Storage.** `<root>/client-audit.jsonl`, mode 0600, written by one mutex-guarded writer. It is opened with `O_APPEND|O_CREAT|O_NOFOLLOW|O_NONBLOCK`, so a FIFO at the path cannot block it, and the writer then requires a regular file owned by the controller user, with one link and `mode&0077 == 0`. At 1 MiB it is renamed to `client-audit.1.jsonl`, at most once per append, for 2 MiB in total; a line that still does not fit is dropped. Hard links are never used, because relocation refuses them. Writes are best effort and not fsynced; any failure drops the line and never fails the request. A short write, for example on a full disk, can leave a torn final line; readers skip a final line without a newline.
- **Isolation from the marker.** The audit is never stored in SQLite and never passes through the ledger commit, and it resolves the operation only from the router and the static route table, so audited reads never advance the change marker.
- **Lifetime.** Entries are bounded by size and displaced only by rotation. Nothing expires them by time, purge does not touch them, and relocation carries them as inventoried regular files. A relocation fixture shows both files inventoried with their sha256, carried byte-identically and appended to by the controller at the target.
- **Test vectors.** All headers at their maximum; Actor, Origin and Passive-Read invalid with every other header at its maximum, the longest line; a duplicated header; one invalid value per header; both context rules; an invalid method; a gate refusal and a redirect; refusal of a symlink, a hard link, a directory, a 0644 file and a FIFO; rotation; a disconnect; and 32 concurrent requests.

## Sensitivity classification and event allowlist

Published by TASK-050; the kind-coverage, field-path and handle-denylist tests keep the allowlist equal to the emitted kinds.

- Haepari redacts nothing. An observer copies only the fields listed here, on its server side, before any browser response, the same way for pages, streams and resynchronization records. An unlisted field or kind is denied, historical kinds included.
- Every displayable string that originates in caller, spec or operator input is untrusted text and is rendered escaped, including allowlisted event payload fields.
- **Element rule for refs.** A consumer removes each `context_refs` element of the form `aq:haepari:lock-request:*` before display and keeps the others. For example, `["aq:git:repo:ab12…","aq:haepari:lock-request:9f3c…"]` is displayed as `["aq:git:repo:ab12…"]`.
- Artifact paths, manual observer labels and evidence references are local-only or never displayed. This is deliberately stricter than the registration-time draft classification, which rendered them escaped.

Shared projections:

| Object | Displayable | Escaped text | Never or local-only |
| --- | --- | --- | --- |
| Receipt (`receipt`, `snapshot`, `resync`) | `job_id`, `job_revision`, `job_state`, `result_status`, `resource_id`, `resource_config_revision`, `resource_availability_revision`, `resource_availability`, `slot`, `lease_generation`, `resource_occupancy`, `global_occupancy`, `capacity_delta`, `verdict`, `event_cursor`; `admission.{sequence,submitted_digest,input_digest,resource_id,resource_config_revision,environment_profile_digest,admitted_at}` | `admission.environment_profile_id` | `admission.request_key`, `admission.object_id` |
| Result | `schema`, `job_id`, `resource_id`, `resource_revision`, `lease_generation`, `job_state`, `resource_availability`, `workload_outcome`, `evidence_completeness`, `cleanup_outcome`, `final_verdict`, `native_exit_code`, `native_signal`, `timings` | `reason` | `artifacts`, `logs`, `evidence_gaps`, `observations`, `protected_evidence` |
| ResourceStatus | `resource_id`, `kind`, `configuration_digest`, `config_revision`, `availability_revision`, `availability`, `capacity`, `occupancy`, `lease_generation`, `idle_since`, `advisory_grants`, `advisory_queued` | `reason` | `mutation` (holds the mutation key) |
| Error | `code`, with its class and retryability from the error table | — | `message` |

Per remote read operation:

| Operation | Displayable | Escaped | Never or local-only |
| --- | --- | --- | --- |
| `resources.list` | `resources[]` (ResourceStatus), `next_cursor`, `more` | per ResourceStatus | per ResourceStatus |
| `resource.inspect` | ResourceStatus | `reason` | `mutation` |
| `jobs.list` | `jobs[].{receipt,queue_position,result}` (per the projections), `next_cursor`, `more` | `jobs[].suite`, `jobs[].context_refs` (element rule) | per the projections |
| `inspect` | `receipt`, `result`, `queue_blocker.details.resource_id` | `queue_blocker.reason`, `suite`, `context_refs` | `supplementary`, which contains the artifact-root host path |
| `events` (page and follow) | `events[].{cursor,job_id,kind}` plus the per-kind payload allowlist below; `resync` and `snapshot` (Receipt); `current_cursor`, `next_cursor`, `more`; follow records `schema`, `type`, `job_id`, `cursor`, `reason` (end) and `error.code` | allowlisted payload strings | unlisted payload fields and kinds; `identity`; `error.message` |
| `locks.list` | `installation_id`, `now`, `more`, `next_cursor`; `requests[].{lock_id,state,sequence,generation,slot,queued_at,queue_deadline,granted_at,liveness_deadline,max_hold_deadline,liveness_seconds,max_hold_seconds,ended_at,forced}` | `requests[].{holder,reason,context_refs}` | `requests[].{request_id,request_key,grant_id}` |
| `changes.wait` | `epoch`, `generation` | — | — |

Never displayable anywhere: `grant_id`, lock `request_id`, every `request_key`, `mutation_key` and `MutationKey`, `plan_token`, `page_token`, `LocalIdentity` (`identity` and `Identity`, including `Nonce`), parent-context values, VM UUID and MAC address, `boot_id`, `controller_owner`, `RetainedPath`, workspace and Job-root paths, workload `argv` and `environment`, and operator evidence text.

Local-only operations: logs, artifacts, recovery plans, `operator.projection`, `doctor` and supplementary evidence.

Per-kind event payload allowlist. It covers all 54 emitted kinds, and keys match exactly, including PascalCase keys.

| Kind | Allowed payload fields |
| --- | --- |
| `admitted` | `resource_id`, `submitted_digest` |
| `reserved` | `slot`, `lease_generation`, `reserved_at` |
| `ready`, `collecting`, `cleaning`, `settling` | `from` |
| `run_intent` | none |
| `runner_receipt` | `kind` |
| `workload_observed` | `started`, `workload_outcome`, `native_exit_code`, `native_signal` |
| `execution_deadline` | `termination` |
| `cancel_requested` | `from`, `to`, `deferred` |
| `preparation_stopped` | `reason`, `no_owned_effect`, `outcome.{started,workload_outcome,native_exit_code,native_signal}` |
| `termination_proven` | `NoOwnedEffect` |
| `finished` | `verdict`, `cleanup_outcome`, `reason` |
| `interrupted` | `reason`, `from`, `resource.{resource_id,availability,capacity,occupancy}` |
| `queue_blocked` | `reason`, `details.resource_id` |
| `resource_availability` | `availability`, `cause` |
| `awaiting_manual` | `lease_generation`, `required_scenarios`, `manual_deadline` |
| `manual_completed` | `scenarios[].{id,status}` |
| `manual_aborted`, `manual_abandonment_intent` | `reason` |
| `manual_preparation_stopped` | `outcome.{started,workload_outcome,native_exit_code,native_signal}` |
| `manual_prepare_intent`, `local_workspace`, `no_effect_observed`, `power_start_refused`, `phase_reconciled`, `vm_plan`, `vm_prepared`, `vm_retained`, `vm_transport_binding`, `vm_transport_admission` | none |
| `diagnostic` | `schema`, `cause` |
| `reconciliation_required` | `reason` |
| `clock_discontinuity` | `observed_at` |
| `live_reconciliation` | `reason`, `from`, `quarantine_revision` |
| `live_availability_restored` | `resource_id`, `quarantine_revision` |
| `phase_intent`, `phase_observed` | `phase`, `budget_seconds`, `started_at`, `deadline`, `observed_at`, `completed`, `outcome`, `evidence_completeness` |
| `recovery_intent` | `action`, `next_state`, `automatic`, `no_owned_effect` |
| `no_effect_classified` | `failure_kind`, `vm_unavailable`, `availability_revision` |
| `power_effect_intent` | `effect` |
| `power_command_returned` | `effect`, `success` |
| `power_observed` | `state`, `stage`, `no_command` |
| `power_cessation` | `expected_stage`, `target_power`, `victim_power` |
| `purge_intent`, `purge_completed` | `expected_revision` |
| `evidence_recovery_intent` | `action` |
| `evidence_recovery_observed` | `stage`, `complete` |
| `vm_retire_intent` | `deadline` |
| `vm_ssh_exchange_start`, `vm_ssh_exchange_complete` | `operation`, `complete`, `duration_ms`, `exit_code`, `transport_failed`, `archive_bytes`, `runner_bytes`, `stdout_bytes`, `stderr_bytes` |
| `vm_ssh_measurement_gap` | `reason` |
| `resync_checkpoint` | `purged_through` |

Six helpers emit 16 kinds from a kind argument rather than a literal: `AdvanceLocal` (`ready`, `collecting`, `cleaning`, `settling`), `RecordLocalPhase` (`phase_intent`, `phase_observed`), `RecordVMPrepared` (`vm_prepared`, `vm_retained`), `recordVMTransportFact` (`vm_transport_binding`, `vm_transport_admission`), `RecordVMSSHMeasurement` (`vm_ssh_exchange_start`, `vm_ssh_exchange_complete`) and `retentionEvent` (`purge_intent`, `purge_completed`, `evidence_recovery_intent`, `evidence_recovery_observed`). Three tests in `internal/managed` keep this table equal to the code:

- **Kind coverage.** It parses the package source, resolves the six helpers' kinds and every literal kind, and fails unless they equal the 54 kinds of this table, so a new kind must update it.
- **Field paths.** It builds each payload from its source type or literal and asserts that every allowlisted path is emitted for its kind as a scalar or an array of scalars, which catches casing drift such as `NoOwnedEffect`.
- **Handle denylist.** No segment of an allowlisted path may name a never-displayable handle. Matching ignores case and `_`. It also refuses the key `path` and keys ending in `uuid`, `root`, `paths`, `reference`, `references` or `boot`, such as `vm_uuid` or `object_paths`. Negative controls such as `identity.RunID` prove that the check fails.

## Limitations

- The peer check is implemented on darwin only. A real cross-user refusal is not observed ([DF-013](../deferred-feedback.md#df-013-live-foreign-uid-peer-refusal)).
- No check compiles the `!darwin` peer file, because no Linux build or cross-build is run; the unsupported branch is tested through a darwin seam.
- Stored-record corruption that surfaces as `INVALID_REQUEST` is classified `fix_request`.
- A wiped and recreated store at the same path keeps its `installation_id`; only the epoch change reveals it.
- The marker may advance without a visible change, and consumers must tolerate it.
- While an interrupted local Job is reconciling and the wall clock is behind a phase time it recorded (a backward clock step), periodic reconciliation records a clock-discontinuity diagnostic about once per second for that Job until the clock passes the recorded time. Each one is a visible Job revision and event, so the marker advances at that rate ([DF-014](../deferred-feedback.md#df-014-periodic-clock-discontinuity-diagnostics)).
- Schema 14 is a one-way upgrade.
- An older system controller appears `unavailable` to Gul until a separately authorized upgrade (D52, D33).
