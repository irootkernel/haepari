# Advisory lock contract

Design Revision 3.4. This contract owns `kind: lock` resources and the `haepari lock` command family. [ADR-0017](../architecture-decision-records/0017-advisory-named-locks.md) records the decision.

## Purpose and limits

**What a lock does.** Cooperating tools queue for a named lock, wait until it is their turn, run their own work, then release the lock. Ordinary Mulgae reviews use the `mulgae-review` lock with capacity one.

**What a lock does not do.** A lock is advisory:

- It coordinates the callers that use it.
- It protects no Haepari-owned state and grants no execution permit.
- Haepari never runs, observes or interprets the holder's work.
- A caller that skips the lock is outside its guarantee.

**How it differs from the deferred external lease** ([ADR-0014](../architecture-decision-records/0014-external-execution-leases.md) and [ADR-0015](../architecture-decision-records/0015-linked-recovery-segments.md)):

- A lock has no activation, execution intent, native-reference binding, settlement or continuation.
- A grant ends when its holder stops renewing it, or at its maximum hold.
- A lock never counts toward managed resource occupancy or the controller-wide `global_limit`.

**Why expiry is allowed here.** Managed work is never taken over on a timer. Advisory grants are the one exception, because they protect no Haepari-owned work.

**The deferred lease's blockers do not apply.** A grant whose holder vanished expires after its liveness window, so no capacity is stranded for long (B1). There are no continuation links, so none can dead-end (B2).

## Lock resource

A lock is registered like any resource, with `haepari.resource/v1` and `kind: lock`.

| Field | Meaning | Default |
| --- | --- | --- |
| `id` | Lock name, such as `mulgae-review` | — |
| `capacity` | Grants that may be held at once | 1 |
| `liveness_seconds` | A grant must be renewed within this window, or it ends | 120 |
| `max_hold_seconds` | Upper bound from grant time, including every renewal. Set it at or above the holder tool's maximum run time. | 21600 |
| `revision` | Resource revision for updates | 1 |

A lock resource has no adapter or execution mode. See the [lock resource example](../examples/resource-lock.template.json).

**Availability.** A lock uses only `available` and `paused`.

**Resource commands:**

| Command | Effect on a lock |
| --- | --- |
| `resource pause` | Stops new grants. Existing grants continue until they end. |
| `resource resume` | Re-enables grants. |
| `resource recover` | Returns `UNSUPPORTED`. |
| `resource remove` | Requires no queued or granted request. |
| `resource update` | Applies to grants made afterwards. Lowering capacity never revokes a current grant. |

## Commands

| Command | Contract |
| --- | --- |
| `haepari lock acquire <lock> --request-key <key> --holder <label> [--context-ref <ref>]... [--queue-seconds <n>] [--wait] [--timeout <duration>] --json` | Atomically queue the request, or grant it when a slot is free and nobody is waiting ahead. See the replay and exit rules below. `--context-ref` is repeatable, at most 16, and requires `attribution/v1`. |
| `haepari lock wait <request-id> [--timeout <duration>] --json` | Block until the request is granted or ends. Like `acquire --wait`, it renews the grant it returns, so the caller gets a full liveness window to start renewing. |
| `haepari lock renew <grant-id> --json` | Move the liveness deadline to `now + liveness_seconds`, never past grant time plus `max_hold_seconds`. After the grant ends it fails with `LOCK_EXPIRED`. |
| `haepari lock keepalive <grant-id>` | Renew every `liveness_seconds / 3` until the grant ends, then exit. Stopping the process stops the renewals. |
| `haepari lock release <grant-id> --json` | Release the grant. An exact replay of the caller's own release returns the original receipt and exits 0. Releasing a grant that ended some other way returns its terminal receipt and never touches a later grant. |
| `haepari lock cancel <request-id> [--force --reason <text>] --json` | Remove a queued request. If the request is granted, release the grant in the same transaction. `--force` records an operator action and its reason. |
| `haepari locks list [--lock <id>] [--active] [--attribution] [--limit <n>] [--cursor <cursor>] --json` | Show the installation ID and each lock ID, request ID, grant ID/generation, holder label and state, with waiters in FIFO order and every deadline. This supplies read-only inherited-grant validation. `--active` and `--attribution` require `observer-reads/v1`; see the list rules below. |
| `haepari lock release <grant-id> --force --reason <text> --json` | Operator release. The receipt records the reason. |

**Queue deadline.** A lock has no default queue deadline. A request waits until it is granted or cancelled, unless `acquire` sets `--queue-seconds`.

**Replay.** Resending `acquire` with the same key and payload returns the stored receipt together with the request's current state. It never creates a second request. A request that has ended cannot be revived; a new acquisition needs a new key.

**Attribution.** With `attribution/v1`, `acquire` records optional context references beside the request, under the [observer contract](observer.md#attribution): explicit `--context-ref` values first, then the CLI-only `AQUARIUM_CONTEXT` refs. Refs stay outside the payload digest, which still covers only `lock_id`, `request_key`, `holder` and `queue_seconds`, and outside the request key and receipts. The first recorded value wins: a replay with different, missing or reordered refs returns the original reply, is not a conflict and changes nothing. Lock replies (`receipt` and `current`) never carry refs.

**Request keys.** Lock request keys are scoped to the lock within one installation. They are separate from job request keys. Callers persist the key and the full payload before sending, so a replay sends identical content. The holder label is part of the payload.

**Grants and identity.** Every grant starts a new generation of its slot. The grant ID is a random identifier. `locks list` shows it, because same-user code is outside the security boundary anyway. The holder label is a non-secret description, such as the tool and run. The controller handshake and lock inspection expose its stable installation ID, so an inherited grant can be checked against the currently selected installation.

**Nested callers.** A caller whose parent context occupies managed capacity cannot acquire a lock; it gets `NESTED_ACQUISITION_REJECTED`. The [nested acquisition rule](managed-transitions.md#nested-acquisition) covers locks.

## Transitions

Every lock mutation first applies the lock's due deadlines, in the same transaction. After a restart or wake, deadlines are applied before any new grant.

| Previous state | Event | Guard | Next state | Durable record |
| --- | --- | --- | --- | --- |
| absent | acquire | Valid lock, payload and refs; new key; caller not nested | granted if the lock is `available`, a slot is free and no earlier request waits; otherwise queued, also while the lock is `paused` | Request with payload digest, FIFO sequence and queue deadline, and its refs row when refs were sent; on grant, the grant ID, generation, liveness deadline and maximum-hold deadline |
| any existing | acquire replay | Same key and payload; refs, if any, valid but otherwise ignored | unchanged | Stored receipt plus the current state |
| any existing | acquire with a reused key | Same key, different payload | unchanged | `CONFLICT` |
| queued | a slot frees, or the lock is resumed | Request is the FIFO head and the lock is `available` | granted | Grant fields as above. Recorded in the transaction that freed the slot or resumed the lock. |
| queued | cancel | — | cancelled | Cancellation receipt, forced or not |
| queued | queue deadline passes | The request set `--queue-seconds`, and its persisted UTC deadline passed | queue_expired | Expiry receipt |
| granted | renew | Before the liveness and maximum-hold deadlines | granted | New liveness deadline, capped at the maximum hold |
| granted | release, or cancel of the request | Grant ID matches the current generation | released | Release receipt. The next waiter is granted in the same transaction. |
| granted | force release | Operator action with a reason | released | Forced receipt with the reason. The next waiter is granted in the same transaction. |
| granted | liveness or maximum-hold deadline passes | Persisted UTC deadlines | hold_expired | Expiry receipt with the deadline that passed. The next waiter is granted in the same transaction. |
| released, cancelled, queue_expired or hold_expired | release or renew | Stale grant or request | unchanged | Release returns the terminal receipt; renew returns `LOCK_EXPIRED` |

**Unclaimed grants.** A waiter can disappear before it is granted, for example when a tool call's time limit ends a `--wait`. Such a grant is never renewed. It ends as `hold_expired` after one liveness window, and the next waiter is granted. `acquire --wait`, `lock wait` and an acquire replay each renew the grant they return, which counts as claiming it.

**Durability.** Requests, grants, FIFO order and every deadline live in the controller's SQLite store and survive restarts. Deadlines are persisted UTC instants under the [managed clock rules](managed-transitions.md#deadlines-and-restart). A backward clock jump cannot extend a deadline.

**Startup and wake.** Holders cannot renew while the controller is stopped or the host sleeps. So on startup and on wake, before applying deadlines, the controller moves each live grant's liveness deadline to at least `now + liveness_seconds`, never past its maximum hold, and records the discontinuity. A holder that is still running then renews normally. A holder that died ends one window later. A restart or wake therefore never releases a grant that is still being renewed.

## Exits and errors

| Result | CLI exit |
| --- | --- |
| The command succeeded. The request is queued (no `--wait`) or granted, a release, renew or cancel took effect, or the caller's own release was replayed | 0 |
| Invalid input, `CONFLICT`, `NESTED_ACQUISITION_REJECTED`, `NOT_FOUND`, `LOCK_EXPIRED`, `UNSUPPORTED` | 2 |
| The request has ended without a current grant: cancelled, queue_expired, hold_expired or released. This includes a replay of an ended request. | 4 |
| The caller's wait timeout passed; the request stays queued | 5 |
| Transport uncertain or controller unavailable; resend the same key | 6 |

With `--wait`, `acquire` exits 0 only while the request is granted.

The capability identifier is `advisory-lock/v1`.

## Typical use

**Mulgae (recommended integration).** MCP and the CLI start reviews through one shared path in Mulgae. Mulgae acquires `mulgae-review` exactly once, at that shared start:

1. Persist the key and payload.
2. Acquire and wait for the grant. The queue wait happens inside the review run, so the agent's own tool calls are not held open.
3. Renew the grant from inside the running review process.
4. As the acquiring owner, release on every path: success, failure and cancellation.

**Owned and borrowed grants.** An invocation that acquires a grant owns its renewal and eventual release. It also owns cancellation of its request. It may pass an inherited-grant reference through `HAEPARI_LOCK_GRANT` with installation ID, lock ID, grant ID and generation. A nested invocation that inherits this reference borrows the grant: it must not renew, release, cancel or force-release the parent's request/grant, including on child failure or cancellation. Renewal stays with the owner; v0.1.0 has no ownership transfer. Advisory expiry does not terminate the holder's native work.

Before skipping acquisition, the borrower performs a read-only lookup on its selected Haepari installation and requires matching installation ID, intended lock ID, current grant ID/generation and `granted` state with unexpired deadlines. An environment variable alone is not proof. Wrong installation/lock is `CONFLICT`; ended or stale grants are `LOCK_EXPIRED` (an unknown grant is `NOT_FOUND`). Return that condition to the owning integration; do not silently acquire under another key. This is a same-user coordination check, not a new security boundary. `use-mulgae` does not acquire a separate lock.

**A caller without an in-process holder.**

1. Run `acquire --wait`.
2. If a tool-call time limit ends the wait, resend the same `acquire` with the same key and payload. This works even if the request ID was never printed. `lock wait <request-id>` also works when the ID is known.
3. Once granted, keep `haepari lock keepalive <grant-id>` running in the background while the work runs.
4. Release at the end.

**Limits of the lock:**

- **Stopped holder.** If the holder process stops, renewals stop and the grant ends after one liveness window.
- **Overlap.** Two holders can briefly overlap in two cases:
  - work outlives `max_hold_seconds`;
  - a holder's renewals stop while its work keeps running, for example when its renewal thread hangs.

  The lock is advisory, so the worst case is the same as having no lock.

## Current native implementation

TASK-035 exposes the advisory commands through the existing version-1 Unix HTTP protocol. Both the foreground handshake and standalone capability output advertise `advisory-lock/v1`. Advisory mutation bodies require exact field spelling and reject null or unknown fields, including lock pause/resume. Advisory client methods refuse a selected controller lacking that capability before requests. The resource parser uses a closed kind union: lock fields cannot appear on managed resources, and adapter, execution mode, cleanup, VM and guest fields cannot appear on locks, even as empty values. Omitted lock policy fields use the defaults above; explicit zero or null fails. Positive durations must fit Go's duration conversion. Grant and queue deadlines are persisted as UTC JSON timestamps, which can extend beyond the signed-nanosecond range of the separately stored effective-clock highwater. Registration and update validate both policy deadlines in that actual timestamp representation before committing; later expiry, handoff, renewal and startup/wake calculations use the same representation. Holder labels and forced-action reasons are nonempty bounded descriptions, with at most 512 bytes.

| Unix operation | Path and request |
| --- | --- |
| Acquire | `POST /v1/locks/acquire`, with `lock_id`, `request_key`, `holder`, optional positive `queue_seconds` and optional `context_refs` |
| Wait/claim | `GET /v1/locks/requests/<id>/wait?timeout=<duration>`; a caller deadline from greater than zero through 24 h, default 5 min |
| Renew/release | `POST /v1/locks/grants/<id>/renew` or `/release`; action body contains `force` and optional `reason`; renew forbids force/reason |
| Cancel | `POST /v1/locks/requests/<id>/cancel`, with the same force/reason action shape |
| Read-only list | `GET /v1/locks?lock=<id>&limit=<n>&cursor=<cursor>&active=1&attribution=1`; lock/cursor/active/attribution optional, limit 1–100/default 50 |
| Lock resource update/remove/recover | Existing `POST /v1/resources/<id>/<action>`; update has `spec` and `expected_revision`, remove has `expected_revision`, recover has `plan: true` and returns `UNSUPPORTED` |

Lock replies contain `receipt` and `current`. Acquire replay preserves its original acquisition receipt; `current` records any subsequent grant, renewal or end. Release/cancel/expiry persist an immutable terminal receipt. A release replay exits 0 only for the same release action and force/reason; other ended releases exit 4. Cancellation that took effect or replays the same cancellation exits 0; a differently ended request exits 4. `keepalive` bounds its next timer by the returned liveness and maximum-hold deadlines, uses renew and stops with the mapped error when the grant ends (`LOCK_EXPIRED`, exit 2); deliberate interruption exits 6 and performs no release.

List responses contain `installation_id`, effective `now`, FIFO-ordered `requests`, and explicit `more`/`next_cursor`. Cursors bind installation, lock filter and a fixed upper request sequence; a page reports current state in its own read view. Inherited validation walks bounded pages, validating the matching entry against that same page's effective time. It does not infer a grant from another page's clock. An unknown filter yields an empty list; an invalid or mismatched cursor fails rather than starting again. Replies remain within the native envelope bound.

TASK-048 adds two optional list keys under `observer-reads/v1` and the [observer contract](observer.md#read-projections-and-active-filters). Each accepts only the literal `1`, once; any other value or a repeated key returns `INVALID_REQUEST`.

- **Active filter.** `active=1` (`locks list --active`) returns only `queued` and `granted` requests, in request order, and combines with `lock`. It walks the schema-14 partial index of current requests, so ended history does not cost pages. Single-state paging of queued or granted requests alone is deliberately not provided.
- **Opt-in rows.** `attribution=1` (`locks list --attribution`) adds `context_refs` after the row fields of each request that has refs and omits it otherwise. Without the opt-in, pages and rows are byte-identical to v0.1.1, because existing borrowers decode them as closed objects. Lock replies (`receipt` and `current`), the borrower checks and stored `request_json` never carry refs. A stored refs value that no longer decodes returns `STORAGE_UNAVAILABLE` with retry `reconcile` for the opted-in page only.
- **Cursors.** The cursor binds `active` but not `attribution`. A page after `more: true` may have no requests when the remaining current requests ended between pages; it omits `more` and `next_cursor`.
- **CLI.** The CLI checks `advisory-lock/v1` first, so that refusal is unchanged; `--active` or `--attribution` without `observer-reads/v1` then fails with the `UNSUPPORTED` issue and exit 2 before any list request.

TASK-047 decodes `context_refs` outside the four-field `LockAcquireRequest` with the same exact-spelling, no-null and no-unknown-field rules, and validates it before the replay lookup and before any effect; a malformed array returns `INVALID_REQUEST` and consumes no key. The refs row is written in the transaction that creates the request. The existing 1 MiB-plus-4 KiB acquire body limit already fits 16 refs of 256 bytes. The CLI checks `advisory-lock/v1` first, so that refusal is unchanged; explicit refs without `attribution/v1` then fail with the `UNSUPPORTED` issue and exit 2 before any request, and ambient-only refs are omitted with one stderr line.

`HAEPARI_LOCK_GRANT` and `X-Haepari-Lock-Grant` carry a closed JSON reference with `installation_id`, `lock_id`, `grant_id` and positive `generation`. The read-only client helper returns the contract's Conflict/NotFound/LockExpired conditions and never reacquires. The controller validates borrower references before mutations and refuses parent renewal or disposition, including force. A cooperating borrower that validates the grant read-only never calls `lock acquire`, so no record and no refs exist for it; `lock acquire` with `HAEPARI_LOCK_GRANT` set keeps the borrower refusal with or without `--context-ref` (`CONFLICT`, `LOCK_EXPIRED`, `NOT_FOUND` or `INVALID_REQUEST`) and creates no record. A borrowed wait cannot claim/renew the parent. Managed nonterminal blocking lock waits are rejected while the parent occupies capacity; immediate terminal inspection remains available.

The foreground controller uses the read-only macOS `kern.wake_abs_time` marker, which the [Apple XNU source](https://github.com/apple-oss-distributions/xnu/blob/main/iokit/Kernel/IOPMrootDomain.cpp) exposes separately from UTC. It records startup and a changed native wake marker before applying due lock deadlines. Logical injected clock/wake and restart checks cover the ordering and maximum-hold cap; reading the real marker is a bounded host check, not hardware sleep qualification. No service, real UTM execution, provider integration or power-loss qualification is claimed.

## Planned installation relocation boundary

Under the [home and relocation contract](home-and-relocation.md), queued, unclaimed and current grants block relocation; ended request/grant histories and permanent receipts move unchanged. Installation-local locks do not coordinate two controllers against one physical VM. The operator must drain and pause shared use, verify development cleanup/pause and then hand back the resource. TASK-041/043 own those selected boundaries; no new lock API is introduced.
