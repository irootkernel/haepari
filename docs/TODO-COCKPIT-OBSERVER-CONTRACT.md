# Cockpit observer contract

Detailed SOT for [EPIC-011](roadmap/EPIC-011.md), targeting Haepari v0.1.2. The [roadmap](roadmap.md) alone owns Task membership, prerequisites, order and lifecycle status. This dossier integrates the approved execution decisions. It does not announce implemented commands, fields or capabilities, and it authorizes no implementation, installation, release or message.

## Source and authority

Gul plans to become the single cockpit of the tool family. It authenticates the user, reads each tool through a supported contract and shows the result on a phone or desktop. It asked Haepari which project occupies a shared VM or the `mulgae-review` lock, and who is waiting.

The scope comes from the shared interface specification and from Master's decisions recorded in its Appendix A. Haepari reviewed the direction against its own source and documents on 2026-11-29, and Master approved every recommendation of that review; the tables below carry them. The approval covers plan registration only.

The shared interface text is the authority for cross-tool vocabulary: Gul repository (`irootkernel/gul`), `docs/aquarium-interfaces/README.md`, "Aquarium interface set v1", Rev 1.5.1, commit `1e4a710`, read at `062c52b`. TASK-046 moved the citation from Rev 1.0.0 (commit `a53dd0f35e14e687559f7a7f0cc8e32e719ea712`); of the decisions D47–D52 added after D46, only D52 changes Haepari obligations. Decision numbers below, such as D11, refer to its Appendix A, and "§" means one of its sections. Haepari's own requirements, architecture, contracts and ADRs remain the authority for Haepari behavior. Where the two differ, the first Task records a decision before any implementation.

An independent review of the registered plans followed on the same day, and Master decided to apply it to this registration (D31). Its corrections are part of the text below. The gaps that a first Task settles are listed under [Review items for first Tasks](#review-items-for-first-tasks), cited by review ID.

The specification and both reviews are planning input. None grants execution authority or changes a canonical Haepari contract by itself.

## Goal and delivery boundary

| Delivered by this Epic | Not delivered |
| --- | --- |
| Optional attribution on Job admissions and lock requests, returned by read operations | Any mutation routed through Gul |
| Bounded reads of current Jobs and lock requests | A TCP listener, a public service or multi-user authorization |
| A controller-wide blocking change marker | A stored copy of Haepari data outside Haepari |
| A supported same-user observer contract for a named read subset, with peer-ownership enforcement | Changes to the frozen Job, result or envelope schemas |
| A consumer handoff for Mulgae, project wrappers and Gul | Changes in another repository |

Haepari stays an independent product. Every addition is optional, capability-gated and inert when unused. No runtime decision depends on a context reference, a client header or another tool being installed.

## Planning observations

Observed in source and documents at commit `16e5bfc` on 2026-11-29, without running a binary or querying a controller. The first Task rechecks each one before deciding. None is a canonical statement of current behavior.

- Admission identity, receipts and list entries carry no project or workspace field. `suite` is accepted but not returned (`internal/managed/admission.go`, `internal/managed/ledger.go`, `internal/managed/client.go`).
- The Job deduplication digest covers the whole submitted spec. The lock payload digest covers the acquire request, including `holder` (`internal/managed/contract.go`, `internal/managed/locks.go`). Request bodies are closed, so an older controller rejects an unknown field.
- `locks list` pages every request, ended ones included. `jobs list` filters one state at a time.
- Each commit advances an in-process generation that wait and follow readers use. Nothing exposes it controller-wide, and event cursors are scoped to one Job.
- The controller protects its socket with an owner-checked private root and file modes. No peer-credential check was found, although the [architecture](architecture.md) requires one where supported.
- Client commands select an installation through `HAEPARI_HOME` or the native default. The socket is `control.sock` in that root.
- A `GET` is not always a pure read. Lock wait claims and renews a grant, Job wait and follow block, and selected-resource doctor runs active host and guest probes.
- An event payload is free-form JSON, and event reads and observer streams return the stored payload unchanged. The `recovery_intent`, `evidence_recovery_intent` and `evidence_recovery_observed` events embed a resource mutation key (`internal/managed/recovery.go`, `internal/managed/evidence_recovery.go`, `internal/managed/ledger.go`, `internal/controller/observers.go`).

### Recheck at `a8d1b3a` (TASK-046)

TASK-046 rechecked each observation by static reading, without running a binary or querying a controller. `git diff --stat 16e5bfc a8d1b3a` changes documentation only, so the code is unchanged since the observation commit.

| # | Observation | At `a8d1b3a` | Evidence |
| --- | --- | --- | --- |
| 1 | No project or workspace field; `suite` accepted but not returned | Still true | `admission.go:18-29`; `ledger.go:61-78`; `client.go:80-95`; `contract.go:38` |
| 2 | The Job digest covers the whole spec; the lock digest covers the acquire request; bodies are closed | Still true, with a refinement | `contract.go:303`; `locks.go:502-503`; `server.go:223`; `lock_body.go:45`. The lock digest marshals the whole request struct, so `context_refs` must stay outside `LockAcquireRequest`. |
| 3 | `locks list` pages ended requests; `jobs list` filters one state at a time | Still true | `locks.go:747`; `pages.go:17`; `client.go:136-162` |
| 4 | Each commit advances an in-process generation that is not exposed | Wording corrected | `ledger.go:31-58` swaps a broadcast channel; no numeric generation exists. Nothing is exposed controller-wide, and event cursors are scoped to one Job (`ledger.go:98`). |
| 5 | No peer-credential check, although the architecture requires one | Still true | No `LOCAL_PEERCRED`, `Xucred` or `SO_PEERCRED` in the code; `run.go:238-300`; `architecture.md:55`. The pinned `golang.org/x/sys` v0.47.0 has `GetsockoptXucred`. |
| 6 | `HAEPARI_HOME` or the default root; the socket is `control.sock` | Still true | `state/root.go:14,61-65` |
| 7 | A `GET` is not always a pure read | Still true | `controller/locks.go:177`; `server.go:463-522`; `observers.go:189-254`; `doctor.go:20` |
| 8 | Event payloads are free-form; recovery events embed a mutation key | Still true, and wider | The parent-context credential `LocalIdentity.Nonce` (`cancellation.go:293-301`, `nested.go:73,85-91`) appears in at least 15 kinds. `vm_plan` carries argv and environment. `termination_proven`, `power_cessation` and `resource_availability` also carry mutation keys. Every event page and resynchronization snapshot carries `admission.request_key` (`admission.go:159,176`). |

Bare file names are in `internal/managed/` (`admission.go`, `ledger.go`, `client.go`, `contract.go`, `locks.go`, `cancellation.go`, `nested.go`) or `internal/controller/` (`server.go`, `lock_body.go`, `pages.go`, `run.go`, `observers.go`, `doctor.go`); other code paths are relative to `internal/`.

## Approved decisions

| Topic | Decision | Source |
| --- | --- | --- |
| Read surface | The Unix-socket API becomes a supported observer contract for a named read subset. Gul maps the native `haepari.envelope/v1`; the envelope does not change. | Q1 (a), D7 |
| Attribution and identity | `context_refs` travel beside the canonical request. They enter neither the Job deduplication digest nor the lock payload digest. On replay the first recorded value wins and no conflict is raised. | Q2 (a), D11 |
| Ambient context | The short-lived `haepari` CLI reads `AQUARIUM_CONTEXT`. The controller, the runner and every other long-lived process never read it and never pass an inherited value to a workload. This is a bounded, recorded exception to product independence. | Q3 (a), D13 |
| Merge and bounds | Explicit refs come first, then ambient refs, de-duplicated with the first occurrence kept. A malformed explicit ref, or more than 16 explicit refs, is rejected before any effect. An unparseable variable, or one whose `v` is not 1, is ignored as a whole. Each invalid ambient ref, and each ambient ref beyond the sixteenth slot, is dropped individually. Every ambient case proceeds with exactly one diagnostic. Limits: 16 refs per record, 256 bytes per ref, 4,096 bytes for the serialized variable. | D10, D25 |
| Project ref | `aq:git:repo:<sha256>` over the canonical absolute path of the Git common directory, with an optional `aq:git:worktree:<sha256>`. Callers compute it exactly as the specification defines, and Haepari returns it with the record. The controller computes no ref, stores refs opaquely and never accepts a raw path as a ref. | Q4 (a), D12 |
| Change detection | A controller-wide blocking change marker. The HP-REQ-014 rule against status polling stays. | Q5 (a) |
| Remote scope | Read-only. Every mutation is `local_only` in the first operation manifest. | Q6 (a), D16 |
| Errors | A static per-code table: code, HTTP status or exit, action class and retryability. Gul never forwards `message` text remotely. | D8 |
| Client headers | The shared client-context headers are advisory. The controller records them for audit under a bounded rule that the first Task defines. They neither grant nor restrict authority, and absent headers mean a local caller. | D9 |
| Instance binding | One registered instance: an explicit absolute root and a pinned `installation_id`, with no discovery. | D14 |
| Timing | Register now, in the open v0.1.2 cycle. | Q8 |
| Qualification | The exact-candidate real-VM loop stays inside this Epic's qualification Task. | D22 |

## Answered question (D52)

**Q7: which installation Gul binds.** Answered on 2026-12-09 by D52, which amends D14, D18 and D45 (§9, §12 item 1). In production, Gul.app registers the system Haepari installation read-only, by its state root and pinned `installation_id`, with no hardcoded path. All development, testing, qualification and acceptance, including every E26 and E27 run, use isolated temporary installations and never connect to the system installation. Upgrading or restarting the system controller is outside EPIC-011 and Gul (D33) and needs separate authorization. Residual limit: an older system controller appears `unavailable` to Gul until such an upgrade. No Task selects, inspects or changes an installed controller, LaunchAgent or state root on this question's account. TASK-052 restates the answer in the consumer handoff.

## Selected contract (TASK-046)

TASK-046 selected the [observer contract](contracts/observer.md), explained by [ADR-0024](architecture-decision-records/0024-observer-contract.md). Requirements HP-REQ-088–093, cases V73–V80, [DF-013](deferred-feedback.md#df-013-live-foreign-uid-peer-refusal), private store schema 14 (`context-refs-v14`) and the [F1 delta](records/TASK-012-managed-core-freeze.md#epic-011-approved-f1-delta) record the rest. Where the planned-interface text below differs, the observer contract wins.

| Item | Decision | Owner |
| --- | --- | --- |
| Citation | Rev 1.5.1, Gul `1e4a710`, read at `062c52b`, in this dossier, ADR-0024 and the observer contract. | TASK-046 |
| Q7 | Answered by D52 (above). The [roadmap](roadmap.md) and TASK-052 restate it. | TASK-046, TASK-052 |
| TASK-051 VM use | "Master decision (UTM usage grant), Initiative CO interpretation: method A", recorded by the Initiative CO on 2026-12-10 (D-CO-02). Method A is the documented exclusive-use handover in [operations](operations.md#hand-over-one-physical-vm-between-installations). Allowed on the system Haepari: wait for `macos-main` to drain (never cancel or kill other Jobs; stop and report after 60 minutes), pause and resume. Nothing else: no controller upgrade, restart or configuration change, and no system-side registration change. Guards: record the before-state, resume on every exit path, and read back that the original state is restored. The VM is registered only in the isolated candidate installation, which is cleaned up afterwards. The TASK-051 plan owns the procedure; TASK-046 defines no commands. Outcome: method A ran on 2026-12-14 in 2 cycles; cycle 2 completed the loop L0–L8, and both readbacks equalled the before state. It ran after the 2026-12-11 deferral (D-CO-67) and its reversal (D-CO-73); [TESTING](../TESTING.md#observer-qualification-task-051) records the results. | Initiative CO, TASK-051 |
| F3 | Not touched. The reference wrapper passes its project ref through `AQUARIUM_CONTEXT` on its `submit` child only, which works in every version direction, and a failure to compute the ref never blocks submission. Make inputs, their defaults and the consumer input identity are unchanged. A new caller-visible Make input would need an additive F3 delta from TASK-051; none is planned. | TASK-046, TASK-051 |
| Build identity and recipe | On a clean checkout, `make release RELEASE_VERSION=<v> RELEASE_OUTPUT=<fresh dir>` with the toolchain from `toolchains.env` through `tools/toolchain`. Record the archive and `haepari` binary sha256, `go version -m`, `build-metadata.json`, `sw_vers`, `xcrun --show-sdk-version`, `clang --version` and the absolute checkout path. Go stamps `vcs.*` settings, and the build links through the host linker and SDK with an ad hoc signature, so a byte-identical rebuild is promised only for the same commit, clean tree, toolchain, linker, SDK and checkout path. TASK-051 qualifies the binary built from commit C1. At closeout, the Coordinator builds a second binary from the final commit Cf on the same host and path, and shows that `git diff --name-only C1 Cf` touches no build input (Go source, `go.mod`, `go.sum`, `build/`, `tools/`, `toolchains.env`, `packaging/`, embedded assets, `skill/`, `examples/`, and the archived `README.md`, `LICENSE` and `THIRD_PARTY_NOTICES.txt`) and that `go version -m` differs only in `vcs.*` lines. Otherwise TASK-051's package checks rerun on the closeout binary. Gul pins the final commit and the closeout binary; the reply also names the qualified pair and the equivalence evidence. Describe `tool_version` does not identify the artifact. The later official release is built from its own release commit, and Gul re-pins at publication. | TASK-051, TASK-052, Coordinator |

### Consumer evidence for Gul (K5)

Gul's handoff asks for five evidence items. TASK-046 sets the rules, and each item has an owner:

| K5 item | Owner | When |
| --- | --- | --- |
| 1. Final commit and sha256 | TASK-051 (the qualified binary from commit C1), TASK-052 (recipe and identity rule), Coordinator (the closeout binary from Cf and the equivalence evidence; Gul pins the closeout binary) | Coordinator, at closeout |
| 2. Describe, manifest, error table and `installation_id` rules | TASK-050 | Closeout |
| 3. Wait format, marker, `context_refs` examples and the opt-in lock row | TASK-049 and TASK-048 | Closeout |
| 4. Real fault mode | TASK-046 decides ([error table](contracts/observer.md#error-table)), TASK-050 tests, TASK-051 observes, TASK-052 states | Closeout |
| 5. TASK-051 summary and the location of the TASK-052 packet | TASK-051 and TASK-052 | Closeout |

The Coordinator sends all five in one authorized reply to Gul's handoff after the closeout commit. That reply does not send the consumer requests. It states that the packet presents conformance to the published §1.3, §5.1 and §5.2 rules and the Gul reader result.

### Rev 1.5.1 reconciliation

Each delta between Rev 1.0.0 and Rev 1.5.1 that affects Haepari has a disposition. Section names refer to the [observer contract](contracts/observer.md).

| Item | Rev 1.5.1 delta | Disposition |
| --- | --- | --- |
| D-01 | Citation and the §1.3 versioning rule | Adopt: citation above |
| D-02 | Q7 closed by D52 | Adopt: answered question above |
| D-03 | Closed manifest keys (§1.3) | Adopt: no extension keys ([read subset and manifest](contracts/observer.md#read-subset-and-manifest)) |
| D-04 | Observer-read `unavailable` mapping (§2.3, D52) | Adopt the D52 route and name the real fault mode ([error table](contracts/observer.md#error-table)) |
| D-05 | Closed action classes, strict `retryable`, unknown codes (§2.4) | Adopt: six codes; cursor errors are `fix_request`; no `WAIT_TIMEOUT` or `binding_lost`; corruption-only codes stated |
| D-06 | No native message text remotely (§2.4, §11) | Adopt: `error.message` is local-only ([error table](contracts/observer.md#error-table), [sensitivity](contracts/observer.md#sensitivity-classification-and-event-allowlist)) |
| D-07 | Peer check, `Host` and required headers (§3.1, §3.2) | Adopt: all three headers and the darwin peer check ([headers and bootstrap](contracts/observer.md#headers-and-bootstrap), [peer ownership](contracts/observer.md#peer-ownership)) |
| D-08 | Change-marker grammar and bootstrap (§3.4) | Adopt the semantics; **differ** on the wire, which uses the native envelope ([change marker](contracts/observer.md#change-marker)) |
| D-09 | Event page and NDJSON follow on one path (§3.4, §5.2) | Adopt: page in the manifest, follow in Describe `events[]` |
| D-10 | Client-header bounds (§4.1, §4.2, D9) | Adopt ([client-header audit](contracts/observer.md#client-header-audit)) |
| D-11 | Header as the I1 carrier (§4.2, §7.4) | **Differ**: the body field carries refs and the header is audit-only ([carrier and validation](contracts/observer.md#carrier-and-validation)) |
| D-12 | Exact ambient rules (§7.5) | Adopt; the export-truncation and redaction items do not apply, and the diagnostic goes to stderr ([ambient context](contracts/observer.md#ambient-context)) |
| D-13 | Destination limits for Mulgae (§7.5, D37) | Adopt ([native refs, limits and retention](contracts/observer.md#native-refs-limits-and-retention)) |
| D-14 | Identity exclusion, including the lock payload digest (§7.6) | Adopt; "status hash" does not apply ([digests and replay](contracts/observer.md#digests-and-replay)) |
| D-15 | Caller-computed project ref (§7.3) | Adopt, with the `ctypes` `realpath(3)` method ([project refs](contracts/observer.md#project-refs-and-the-reference-caller)) |
| D-16 | Native ref forms (§7.1, §7.8) | Adopt; lock-request refs are never displayed |
| D-17 | Instance binding and socket path (§9) | Adopt, with the recorded limitation ([installation identity](contracts/observer.md#installation-identity)) |
| D-18 | Contract pin format (§9.1) | Adopt the single-file form; the bundle form does not apply ([describe, contract and digests](contracts/observer.md#describe-contract-and-digests)) |
| D-19 | Manifest classes, `blocking`, `effects` (§5.1–§5.4) | Adopt native ids and literal paths; **differ** on `resource.doctor`, which becomes `doctor` |
| D-20 | Read-only remote scope and the operator projection (§10, §11) | Adopt: the whole `operator.projection` path is local-only |
| D-21 | Server-side allowlist per read (§11) | Adopt, per operation |
| D-22 | I4, I6 and step-up revisions (D47, D48, D50, D51) | Not applicable; only the closed-key rule carries over |
| D-23 | Mulgae `PATH` (D52) | Not applicable, except that the packet restates the unchanged root precedence |
| D-24 | v0.1.2 released after EPIC-011, before dependent consumer work | Adopt (TASK-052) |
| D-25 | Cheaper resynchronization after a fault | Adopt: `after=none` right after reconnecting |
| D-26 | Gul's working assumptions for the Haepari cutover | Adopt Describe-root `protocol_version`, `suite` and `context_refs` beside `receipt`, local-only lock wait, logs, artifacts, doctor and projection, and an audit that never advances the marker. **Differ** as listed below. |

The D-26 differences, each a named Gul E27-T1 item that TASK-052 raises:

1. The marker is enveloped, so Gul unwraps `data`.
2. `locks.list` uses `active=1`, not `state`.
3. Reads require the `attribution=1` opt-in. Both `attribution=1` and `active=1` are sent only after `observer-reads/v1` appears in Describe `capabilities`.
4. `RECOVERY_BLOCKED` is a sixth code.
5. The id is `doctor`, not `resource.doctor`.
6. There are two extra capabilities. `attribution/v1` covers writes only; reads go under `observer-reads/v1`, unlike Gul's draft comment.
7. `wait` is `class: local_only`; Gul's draft has `read` with `remote: false`.
8. The manifest has 29 entries with literal action paths; the draft has 15.
9. Jobs `active=1` covers every non-finished state; Gul's fixture filters only `queued` and `running`.
10. Describe lists all 12 capabilities and `content_origins: []`.
11. `peer_check: uid` is advertised on darwin only.

TASK-048 checked items 2, 3 and 9 against Gul `062c52b`, read only. Gul sends `active=1` on `jobs.list` without checking any capability (`frontend/src/resources-client.ts:72`). It never sends `attribution=1`, although it reads `suite` and `context_refs` from Job entries and lock rows (`frontend/src/resources-model.ts:94,106`). Its provisional contract expects `locks.list` to accept `state=queued|granted` (`internal/cockpit/contracts/haepariobserver/contract.json:143-157`). TASK-052 therefore asks Gul to add `attribution=1` on `jobs.list`, `inspect` and `locks.list`; to gate both `attribution=1` and `active=1` on `observer-reads/v1`, which changes its current ungated `active=1`; and to use `active=1`, not `state`, on `locks.list`.

### Deliberate narrowings

- Single-state lock paging (queued or granted alone), proposed below under read projections, is not delivered. No consumer needs it; one `active` filter covers queued and granted requests.
- The sensitivity classes are stricter than the draft below: artifact paths, manual observer labels and evidence references move from escaped text to local-only or never displayed.

## Authorities and Task ownership

- [Requirements](requirements.md), [architecture](architecture.md), [CLI and jobs](contracts/cli-and-jobs.md) and [locks](contracts/locks.md) own current semantics. TASK-046 owns their selected changes, the new ADR, the new requirement and verification IDs, and the recorded additive deltas to the F1 surface.
- The [home and relocation contract](contracts/home-and-relocation.md) owns root selection and installation identity. This Epic changes neither.
- [Testing](../TESTING.md), [verification](verification.md) and the [toolchain guide](../tools/README.md) own executable checks and evidence boundaries. TASK-051 owns candidate qualification.
- [External requests](to-external.md) and the [producer packet](handoffs/haepari-to-aquarium.md) own consumer-facing requests. TASK-052 prepares them; each consumer owns its own change.

Use the seven Task definitions in the Epic as the work breakdown. Existing requirements and historical acceptance stay unchanged until the owning Task delivers and reviews its canonical updates. Next free identities at registration: ADR-0024, HP-REQ-088, V73, DF-013 and private store schema 14. TASK-046 assigned ADR-0024, HP-REQ-088–093, V73–V80, DF-013 and schema 14.

## Planned interfaces

These are future deliverables, not current native capabilities. This section keeps the registration-time proposals; TASK-046 fixed the names and rules in the [observer contract](contracts/observer.md), which wins where they differ.

### Attribution

Proposed capability: `attribution/v1`.

- **Request.** `POST /v1/jobs` and `POST /v1/locks/acquire` accept an optional `context_refs` array beside the existing fields. The CLI adds a repeatable `--context-ref` to `submit`, `run` and `lock acquire`.
- **Gating.** A caller sends the field only when hello advertises the capability. Proposed rule: an explicit ref against a controller without the capability is refused before admission; ambient refs alone are omitted with one diagnostic.
- **Storage.** Refs are stored beside the admission and the lock request in a new private store schema. Migration invents no refs for existing records and changes no historical payload byte or digest.
- **Projection.** `jobs list` and `inspect` return refs as a sibling of `receipt`; each `locks list` request row carries them; an empty set is omitted. `jobs list` and `inspect` return a Job's submitted `suite` the same way. A lock request has no suite, and its row gains none.
- **Native refs.** `aq:haepari:job:<job-id>`, `aq:haepari:lock-request:<request-id>` and `aq:haepari:resource:<id>`, each unique within one installation named by `installation_id`. A lock-request ref contains a handle and follows the handle rule below. Grant IDs are never refs.
- **Workloads.** Haepari injects no context into a workload or guest environment. A workload sees the variable only when its admitted spec declares it.
- **Meaning.** Refs are attribution hints. Haepari validates grammar and bounds only and takes no scheduling, admission or authorization decision from them.

### Read projections and active filters

- `locks list` gains a state filter covering queued, granted and both together.
- `jobs list` gains a filter that selects every non-finished state in one page sequence.
- Cursors bind the new filters as they bind the existing ones.

### Controller-wide change marker

Proposed capability: `controller-observation/v1`.

- A blocking read, proposed as `GET /v1/changes/wait?after=<marker>&timeout=<duration>` with CLI `haepari changes wait`.
- It is addressed with `after` and `timeout` and returns an `epoch` that changes when the controller restarts and a `generation` that advances with committed state changes.
- A changed epoch means "read everything again". The marker carries no data and no history, and it is neither progress nor authority.
- The caller's timeout is bounded. TASK-046 decides how the nested-caller rules apply.

### Observer profile

- **Peer ownership.** The controller rejects a connection whose peer user differs from its own, where the platform supports the check. Filesystem permissions remain mandatory.
- **Describe and manifest.** `GET /aquarium/v1/describe` and `GET /aquarium/v1/operations` name the read subset. The describe document publishes the peer check as `uid`, the installation identity as `instance_id`, the required protocol headers, the capabilities, and the `ndjson` and `wait` event entries. Each manifest operation has an identifier, method, path, class and remote eligibility, plus a `blocking` marker and an effect value such as `active-probe` where they apply. The manifest carries the per-code error table, including the mapping of the native retry classification.
- **Protocol.** The existing protocol headers and version negotiation stay required, and a socket request with `Host: localhost` is accepted. The native envelope is declared, not replaced. The profile is inert: a controller that no observer registers behaves exactly as before.

### Sensitivity classification

| Class | Fields |
| --- | --- |
| Kept server-side, never sent to a browser | Grant IDs, lock request IDs, lock and Job request keys, resource mutation keys, recovery plan tokens, artifact page tokens, and any ref or event payload field that contains one of them; every event payload field outside the display allowlist; the whole payload of an event kind the allowlist does not name |
| Untrusted text, rendered escaped | `holder`, forced-action and resource reasons, allowlisted event payload fields, artifact paths, manual observer labels and evidence references |
| Local-only | Logs, artifact content, recovery plans, the `view=config` projection, selected-resource doctor |
| Displayable | States, verdicts, timings, counts, queue position, deadlines, `installation_id`, resource IDs, profile IDs and digests, and context refs that contain no handle |

An event payload is never displayable as a whole (review R1-02, R4-04). The recovery events listed in the planning observations carry a resource mutation key, and escaping does not remove it. TASK-046 defines a display allowlist per event kind, and TASK-050 publishes it with the classification. An observer applies the allowlist on its server side before any browser response, the same way for pages, streams and resync records. It drops every unlisted field and every unlisted kind, then escapes what remains. The native event read and the stored payloads do not change.

## Compatibility rules

- `haepari.job/v1` and `v2`, the result schemas, `haepari.envelope/v1`, protocol version 1 and the existing exit table do not change.
- Every F1 delta is additive and separately recorded. Machine help entries are appended, never rewritten.
- An older CLI with a newer controller, and a newer CLI with an older controller, keep working for requests without refs.
- Saved-key recovery is unaffected: the same key and canonical request recover the original admission whatever refs accompany the replay.
- An absent ref means unknown. It is omitted, never shown as an empty project.

## Acceptance matrix

| Owner | Required observations |
| --- | --- |
| TASK-046 | Decision-complete contract, ADR, requirement and case mappings; each observation above rechecked against the current tree |
| TASK-047 | First-writer-wins replay with different, missing and reordered refs; unchanged digests; explicit and ambient merge, bounds and refusals; capability gating in both version directions; migration from the prior schema |
| TASK-048 | Refs and `suite` in Job reads and refs in lock reads; active filters with stable cursors; history excluded without losing a current entry |
| TASK-049 | No lost change between read and wait; restart seen as a new epoch; bounded timeout; no wake-up from clock-only progress |
| TASK-050 | Foreign-peer refusal on a supported platform; manifest equal to the served read subset; every mutation classified local-only; error table equal to the implemented mapping; an event-payload allowlist that covers every emitted event kind and names no field carrying a handle |
| TASK-051 | Common gates; storage compatibility; packaged skill and reference caller, including its project ref on a case-insensitive volume and through a symlinked parent; exact-candidate small already-running single-VM loop under its own execution envelope |
| TASK-052 | Complete consumer requests and producer evidence, with candidate evidence separated from later official checks |

Use pinned toolchains, focused checks first and the existing common gate. Use local and fake-native fixtures for fault paths. No soak, extra VM, power experiment or provider review is added. A required physical observation needs its own authorized envelope; a missing one blocks only its dependent acceptance.

## Review items for first Tasks

The review confirmed these gaps and assigned them to the first contract Task. TASK-046 settled each one in the [observer contract](contracts/observer.md) and gave its acceptance to the Task named beside it. None carries an open Master question, and Q7 is answered (D52).

| Review | Item to settle | Owner | Settlement (TASK-046) |
| --- | --- | --- | --- |
| R1-19 | The contract pin has no byte rule. Name the exact bytes the digest covers for the Haepari profile, and state whether the operation manifest and the error table are inside the pin. | TASK-046, TASK-050 | Single-file contract digest over the exact file bytes; the manifest and its error table have their own digest ([describe, contract and digests](contracts/observer.md#describe-contract-and-digests)). Acceptance: TASK-050, V77. |
| R1-26 | Sixteen refs of 256 bytes exceed the 4,096-byte variable before any JSON syntax. Define how the CLI measures and fits an oversized ambient value, following the shared rule, and test at 4,095, 4,096 and 4,097 bytes. | TASK-046, TASK-047 | Raw bytes counted before parsing; 4,095 and 4,096 bytes parsed, 4,097 ignored whole ([ambient context](contracts/observer.md#ambient-context)). Acceptance: TASK-047, V73. |
| R1-28 | Stored attribution has two possible carriers. Fix the `context_refs` body field as the carrier on the two create operations, and decide whether an `Aquarium-Context` header there is audit-only, plus the precedence and de-duplication when both arrive. | TASK-046 | The body field is the only stored carrier; the header is audit-only, never merged ([carrier and validation](contracts/observer.md#carrier-and-validation)). Acceptance: TASK-047, V73. |
| R1-30, R4-13 | The controller checks the protocol headers before it dispatches, so a client cannot learn them from describe. Record the three header names, their value sources, the hello exception and the bootstrap order in the profile and the producer packet, and verify cold discovery from the registered values alone. | TASK-046, TASK-050, TASK-052 | Header names, value sources, the hello exception and the bootstrap order ([headers and bootstrap](contracts/observer.md#headers-and-bootstrap)). Acceptance: TASK-050 (V77), TASK-052 (V80). |
| R1-36 | The change-marker read has no bootstrap rule. Define the initial marker, the order of baseline capture and first read, the marker encoding, the timeout result and the epoch-reset behavior, with a concurrent-change example. | TASK-046, TASK-049 | Initial marker, baseline order, encoding, timeout result, epoch reset and a concurrent-change example ([change marker](contracts/observer.md#change-marker)). Acceptance: TASK-049, V76. |
| R1-37 | The shared text now records that Haepari computes no project ref and stores the one its caller computed, as this dossier does. Record that in the canonical contract, and cover a caller without a Git worktree, an older controller and historical records. | TASK-046 | Haepari stores the caller's ref; no worktree, a failed computation, an older controller and historical records all mean unknown ([project refs](contracts/observer.md#project-refs-and-the-reference-caller)). Acceptance: TASK-047 (V73, V74), TASK-051 (V79). |
| R1-40 | Observer reads return `STORAGE_UNAVAILABLE` with native `reconcile`, but a read has no earlier outcome to look up. Give observation failures their own normalized class, apart from an uncertain write. | TASK-046, TASK-050 | D52 route: observer-read `STORAGE_UNAVAILABLE` has class `unavailable`, with the native wire unchanged ([error table](contracts/observer.md#error-table)). Acceptance: TASK-050, V77. |
| R4-01 | A consumer with a closed row decoder rejects a whole `locks list` page once any row carries `context_refs`; an older Mulgae borrower does. Keep the exact legacy row shape unless the caller opts in, and qualify an older borrower against a page that mixes attributed and unattributed requests. Apply the same check wherever a row type is reused. | TASK-046, TASK-048 | The `attribution=1` opt-in keeps the legacy row shape, and the closed-consumer rule covers every reused row type ([scope and compatibility](contracts/observer.md#scope-and-compatibility)). Acceptance: TASK-048, V75; TASK-051, V74. |
| R4-02 | A Mulgae review could carry 18 refs. Settled by D37: Mulgae sends at most 16, and Haepari's 16-ref limit is unchanged. Keep the bound, and state it in the Mulgae request. | TASK-046, TASK-052 | Bound kept at 16 refs; the Mulgae request states it ([native refs, limits and retention](contracts/observer.md#native-refs-limits-and-retention)). Acceptance: TASK-052, V80. |
| R4-09 | `GET /v1/operator/projection` serves the diagnostic view and the full configuration on one path, and an absent `view` selects the configuration. Give the diagnostic read a dedicated operation or fixed, validated selectors, or keep the whole path out of the read subset. | TASK-046, TASK-050 | The whole `GET /v1/operator/projection` path is local-only ([read subset and manifest](contracts/observer.md#read-subset-and-manifest)). Acceptance: TASK-050, V77. |
| R4-12 | `WAIT_TIMEOUT` returns `retry: none` from Job wait and `retry_same_key` from lock wait. Scope the error table to the profiled operations, and keep the effectful lock wait out of the routed set. | TASK-046, TASK-050 | The error table covers profile-conformant remote reads; `wait` and `lock.wait` are local-only, and `WAIT_TIMEOUT` is absent ([error table](contracts/observer.md#error-table)). Acceptance: TASK-050, V77. |
| R4-14 | No Task implements or verifies the D9 audit record of client headers. Assign bounds, lifetime, absent-header treatment and evidence, and verify that observation traffic alone never advances the change marker. | TASK-046, TASK-050 | Bounds, lifetime, absent-header treatment and a marker negative control ([client-header audit](contracts/observer.md#client-header-audit)). Acceptance: TASK-050, V78. |

## Consumer dependencies

Each item is owned by its consumer. TASK-052 prepares the requests; sending them needs separate authority.

- **Mulgae** passes context refs when it acquires `mulgae-review`, gated on the hello capability. Its holder label stays as it is. It sends at most 16 refs: its project ref, its run ref and up to 14 review refs (D37).
- **Project wrappers** pass the shared project ref through `AQUARIUM_CONTEXT` on the CLI child, or `--context-ref` when they require the record and accept exit 2 from an older CLI or controller. Haepari's own reference caller and paired skill change inside this Epic and use `AQUARIUM_CONTEXT`.
- **Dolgorae** sets the ambient variable for provider processes.
- **Gul** maps the native envelope, sends the protocol headers, handles `ndjson` and `wait`, keeps handles server-side, and projects every event payload through the published allowlist before a browser response.

## Outside this Epic

- Remote-eligible mutations. Candidates at most are Job cancel, resource pause and cancelling a queued lock request; each needs a later decision and a separate Epic. Submit and run, manual completion, recovery, purge, export, resource registration and update, service and relocation commands, and lock acquire, renew and release stay local.
- The deferred external-lease design and its `caller_ref` field stay deferred; this Epic does not revive them.
- Migrating existing output to another envelope.
- Publication, host installation, controller replacement and sending any consumer request. Each keeps its separate authority.

The current registration is documentation only.
