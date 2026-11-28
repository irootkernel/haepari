# Cockpit observer contract

Detailed SOT for [EPIC-011](roadmap/EPIC-011.md), targeting Haepari v0.1.2. The [roadmap](roadmap.md) alone owns Task membership, prerequisites, order and lifecycle status. This dossier integrates the approved execution decisions. It does not announce implemented commands, fields or capabilities, and it authorizes no implementation, installation, release or message.

## Source and authority

Gul plans to become the single cockpit of the tool family. It authenticates the user, reads each tool through a supported contract and shows the result on a phone or desktop. It asked Haepari which project occupies a shared VM or the `mulgae-review` lock, and who is waiting.

The scope comes from the shared interface specification and from Master's decisions recorded in its Appendix A. Haepari reviewed the direction against its own source and documents on 2026-11-29, and Master approved every recommendation of that review; the tables below carry them. The approval covers plan registration only.

The shared interface text is the authority for cross-tool vocabulary: Gul repository (`irootkernel/gul`), `docs/aquarium-interfaces/README.md`, "Aquarium interface set v1", commit `a53dd0f35e14e687559f7a7f0cc8e32e719ea712`. Decision numbers below, such as D11, refer to its Appendix A. Haepari's own requirements, architecture, contracts and ADRs remain the authority for Haepari behavior. Where the two differ, the first Task records a decision before any implementation.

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

## Open question

**Q7: which installation Gul binds.** The choice between the shared installation and another one waits for Master's installation review. D14 already decides the contract side. Until Master answers, no Task selects, inspects or changes an installed controller, LaunchAgent or state root on this question's account. Record the answer here and in the consumer handoff when it arrives.

## Authorities and Task ownership

- [Requirements](requirements.md), [architecture](architecture.md), [CLI and jobs](contracts/cli-and-jobs.md) and [locks](contracts/locks.md) own current semantics. TASK-046 owns their selected changes, the new ADR, the new requirement and verification IDs, and the recorded additive deltas to the F1 surface.
- The [home and relocation contract](contracts/home-and-relocation.md) owns root selection and installation identity. This Epic changes neither.
- [Testing](../TESTING.md), [verification](verification.md) and the [toolchain guide](../tools/README.md) own executable checks and evidence boundaries. TASK-051 owns candidate qualification.
- [External requests](to-external.md) and the [producer packet](handoffs/haepari-to-aquarium.md) own consumer-facing requests. TASK-052 prepares them; each consumer owns its own change.

Use the seven Task definitions in the Epic as the work breakdown. Existing requirements and historical acceptance stay unchanged until the owning Task delivers and reviews its canonical updates. Next free identities at registration: ADR-0024, HP-REQ-088, V73, DF-013 and private store schema 14.

## Planned interfaces

These are future deliverables, not current native capabilities. Names are proposals until TASK-046 fixes them.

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

The review confirmed these gaps and assigned them to the first contract Task. TASK-046 settles each one and gives its acceptance to the Task named beside it. Until then the planned-interface text above stays a proposal on these points. None carries an open Master question; Q7 above is the only one.

| Review | Item to settle | Owner |
| --- | --- | --- |
| R1-19 | The contract pin has no byte rule. Name the exact bytes the digest covers for the Haepari profile, and state whether the operation manifest and the error table are inside the pin. | TASK-046, TASK-050 |
| R1-26 | Sixteen refs of 256 bytes exceed the 4,096-byte variable before any JSON syntax. Define how the CLI measures and fits an oversized ambient value, following the shared rule, and test at 4,095, 4,096 and 4,097 bytes. | TASK-046, TASK-047 |
| R1-28 | Stored attribution has two possible carriers. Fix the `context_refs` body field as the carrier on the two create operations, and decide whether an `Aquarium-Context` header there is audit-only, plus the precedence and de-duplication when both arrive. | TASK-046 |
| R1-30, R4-13 | The controller checks the protocol headers before it dispatches, so a client cannot learn them from describe. Record the three header names, their value sources, the hello exception and the bootstrap order in the profile and the producer packet, and verify cold discovery from the registered values alone. | TASK-046, TASK-050, TASK-052 |
| R1-36 | The change-marker read has no bootstrap rule. Define the initial marker, the order of baseline capture and first read, the marker encoding, the timeout result and the epoch-reset behavior, with a concurrent-change example. | TASK-046, TASK-049 |
| R1-37 | The shared text now records that Haepari computes no project ref and stores the one its caller computed, as this dossier does. Record that in the canonical contract, and cover a caller without a Git worktree, an older controller and historical records. | TASK-046 |
| R1-40 | Observer reads return `STORAGE_UNAVAILABLE` with native `reconcile`, but a read has no earlier outcome to look up. Give observation failures their own normalized class, apart from an uncertain write. | TASK-046, TASK-050 |
| R4-01 | A consumer with a closed row decoder rejects a whole `locks list` page once any row carries `context_refs`; an older Mulgae borrower does. Keep the exact legacy row shape unless the caller opts in, and qualify an older borrower against a page that mixes attributed and unattributed requests. Apply the same check wherever a row type is reused. | TASK-046, TASK-048 |
| R4-02 | A Mulgae review could carry 18 refs. Settled by D37: Mulgae sends at most 16, and Haepari's 16-ref limit is unchanged. Keep the bound, and state it in the Mulgae request. | TASK-046, TASK-052 |
| R4-09 | `GET /v1/operator/projection` serves the diagnostic view and the full configuration on one path, and an absent `view` selects the configuration. Give the diagnostic read a dedicated operation or fixed, validated selectors, or keep the whole path out of the read subset. | TASK-046, TASK-050 |
| R4-12 | `WAIT_TIMEOUT` returns `retry: none` from Job wait and `retry_same_key` from lock wait. Scope the error table to the profiled operations, and keep the effectful lock wait out of the routed set. | TASK-046, TASK-050 |
| R4-14 | No Task implements or verifies the D9 audit record of client headers. Assign bounds, lifetime, absent-header treatment and evidence, and verify that observation traffic alone never advances the change marker. | TASK-046, TASK-050 |

## Consumer dependencies

Each item is owned by its consumer. TASK-052 prepares the requests; sending them needs separate authority.

- **Mulgae** passes context refs when it acquires `mulgae-review`, gated on the hello capability. Its holder label stays as it is. It sends at most 16 refs: its project ref, its run ref and up to 14 review refs (D37).
- **Project wrappers** pass `--context-ref`, including the shared project ref. Haepari's own reference caller and paired skill change inside this Epic.
- **Dolgorae** sets the ambient variable for provider processes.
- **Gul** maps the native envelope, sends the protocol headers, handles `ndjson` and `wait`, keeps handles server-side, and projects every event payload through the published allowlist before a browser response.

## Outside this Epic

- Remote-eligible mutations. Candidates at most are Job cancel, resource pause and cancelling a queued lock request; each needs a later decision and a separate Epic. Submit and run, manual completion, recovery, purge, export, resource registration and update, service and relocation commands, and lock acquire, renew and release stay local.
- The deferred external-lease design and its `caller_ref` field stay deferred; this Epic does not revive them.
- Migrating existing output to another envelope.
- Publication, host installation, controller replacement and sending any consumer request. Each keeps its separate authority.

The current registration is documentation only.
